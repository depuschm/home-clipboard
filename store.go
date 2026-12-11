package main

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

type Item struct {
	ID         string `json:"id"`
	Kind       string `json:"kind"` // text, image, textfile or file
	Text       string `json:"text,omitempty"`
	Truncated  bool   `json:"truncated,omitempty"` // Text holds only the start of a text file
	Name       string `json:"name,omitempty"`
	Size       int64  `json:"size,omitempty"`
	Mime       string `json:"mime,omitempty"`
	DeviceID   string `json:"deviceId"`
	DeviceName string `json:"deviceName"`
	DeviceKind string `json:"deviceKind"`
	Created    int64  `json:"created"` // Unix milliseconds
}

type Device struct {
	ID        string `json:"id"`
	TokenHash string `json:"tokenHash"`
	Name      string `json:"name"`
	Kind      string `json:"kind"` // phone, tablet or desktop
	Created   int64  `json:"created"`
	LastSeen  int64  `json:"lastSeen"`
}

type Settings struct {
	PINHash string `json:"pinHash,omitempty"`
	PINSalt string `json:"pinSalt,omitempty"`
	Keep    string `json:"keep"` // never, 24h, 7d or 30d
}

var keepDurations = map[string]time.Duration{
	"never": 0, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour,
}

type storeData struct {
	Settings Settings  `json:"settings"`
	Devices  []*Device `json:"devices"`
	Items    []*Item   `json:"items"` // newest first
}

// Store keeps everything in one JSON file plus one file per upload.
type Store struct {
	mu   sync.Mutex
	dir  string
	data storeData
}

func OpenStore(dir string) (s *Store, isNew bool, err error) {
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return nil, false, err
	}
	s = &Store{dir: dir, data: storeData{Settings: Settings{Keep: "7d"}}}
	b, err := os.ReadFile(s.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return s, true, s.saveLocked()
	}
	if err != nil {
		return nil, false, err
	}
	if err := json.Unmarshal(b, &s.data); err != nil {
		return nil, false, err
	}
	if _, ok := keepDurations[s.data.Settings.Keep]; !ok {
		s.data.Settings.Keep = "7d"
	}
	// Leftovers from uploads interrupted by a crash.
	parts, _ := filepath.Glob(filepath.Join(dir, "files", "*.part"))
	for _, p := range parts {
		os.Remove(p)
	}
	return s, false, nil
}

func (s *Store) statePath() string         { return filepath.Join(s.dir, "state.json") }
func (s *Store) FilePath(id string) string { return filepath.Join(s.dir, "files", id) }
func (s *Store) TempPath(id string) string { return filepath.Join(s.dir, "files", id+".part") }

func (s *Store) saveLocked() error {
	b, err := json.MarshalIndent(&s.data, "", " ")
	if err != nil {
		return err
	}
	tmp := s.statePath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.statePath())
}

// ---- PIN ----

func hashPIN(pin, salt string) string {
	k, err := pbkdf2.Key(sha256.New, pin, []byte(salt), 200_000, 32)
	if err != nil {
		panic(err)
	}
	return hex.EncodeToString(k)
}

func (s *Store) SetPIN(pin string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if pin == "" {
		s.data.Settings.PINHash, s.data.Settings.PINSalt = "", ""
	} else {
		salt := randomHex(16)
		s.data.Settings.PINHash, s.data.Settings.PINSalt = hashPIN(pin, salt), salt
	}
	return s.saveLocked()
}

func (s *Store) PINEnabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.Settings.PINHash != ""
}

func (s *Store) CheckPIN(pin string) bool {
	s.mu.Lock()
	hash, salt := s.data.Settings.PINHash, s.data.Settings.PINSalt
	s.mu.Unlock()
	if hash == "" {
		return true
	}
	return subtle.ConstantTimeCompare([]byte(hashPIN(pin, salt)), []byte(hash)) == 1
}

// ---- settings ----

func (s *Store) Keep() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.Settings.Keep
}

func (s *Store) SetKeep(keep string) error {
	if _, ok := keepDurations[keep]; !ok {
		return errors.New("unknown setting")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Settings.Keep = keep
	return s.saveLocked()
}

// ---- devices ----

func tokenHash(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

func (s *Store) AddDevice(name, kind, token string) (*Device, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UnixMilli()
	d := &Device{ID: randomHex(8), TokenHash: tokenHash(token), Name: name, Kind: kind, Created: now, LastSeen: now}
	s.data.Devices = append(s.data.Devices, d)
	return d, s.saveLocked()
}

// DeviceByToken finds the signed-in device and notes that it was just seen.
func (s *Store) DeviceByToken(token string) *Device {
	if token == "" {
		return nil
	}
	h := tokenHash(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.data.Devices {
		if subtle.ConstantTimeCompare([]byte(d.TokenHash), []byte(h)) == 1 {
			now := time.Now().UnixMilli()
			if now-d.LastSeen > 60_000 {
				d.LastSeen = now
				s.saveLocked()
			}
			c := *d
			return &c
		}
	}
	return nil
}

func (s *Store) Devices() []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Device, len(s.data.Devices))
	for i, d := range s.data.Devices {
		out[i] = *d
	}
	return out
}

func (s *Store) RenameDevice(id, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, d := range s.data.Devices {
		if d.ID == id {
			d.Name = name
			return s.saveLocked()
		}
	}
	return os.ErrNotExist
}

func (s *Store) RemoveDevice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.data.Devices)
	s.data.Devices = slices.DeleteFunc(s.data.Devices, func(d *Device) bool { return d.ID == id })
	if len(s.data.Devices) == n {
		return os.ErrNotExist
	}
	return s.saveLocked()
}

// ---- items ----

func (s *Store) Items() []Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Item, len(s.data.Items))
	for i, it := range s.data.Items {
		out[i] = *it
	}
	return out
}

func (s *Store) Item(id string) (Item, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range s.data.Items {
		if it.ID == id {
			return *it, true
		}
	}
	return Item{}, false
}

func (s *Store) AddItems(items ...*Item) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	slices.Reverse(items) // the last one added ends up on top
	s.data.Items = append(items, s.data.Items...)
	return s.saveLocked()
}

// RemoveItems deletes the items matching drop, along with their files.
func (s *Store) RemoveItems(drop func(*Item) bool) (int, error) {
	s.mu.Lock()
	var gone []*Item
	s.data.Items = slices.DeleteFunc(s.data.Items, func(it *Item) bool {
		if drop(it) {
			gone = append(gone, it)
			return true
		}
		return false
	})
	var err error
	if len(gone) > 0 {
		err = s.saveLocked()
	}
	s.mu.Unlock()
	for _, it := range gone {
		if it.Kind != "text" {
			os.Remove(s.FilePath(it.ID))
		}
	}
	return len(gone), err
}

// Used is the space the shared items take up, in bytes.
func (s *Store) Used() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for _, it := range s.data.Items {
		if it.Kind == "text" {
			n += int64(len(it.Text))
		} else {
			n += it.Size
		}
	}
	return n
}
