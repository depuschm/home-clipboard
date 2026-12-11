package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"rsc.io/qr"
)

const (
	sessionCookie  = "hc_session"
	maxTextMessage = 1 << 20  // 1 MB
	maxTextFile    = 1 << 20  // larger text files are treated as plain files
	inlineText     = 32 << 10 // text files up to this size are sent to the page whole
	previewChars   = 4000
)

// The page may only talk to this server: no fonts, scripts or anything else
// from the internet.
const appCSP = "default-src 'self'; img-src 'self' blob: data:; media-src 'self' blob:; " +
	"style-src 'self'; script-src 'self'; connect-src 'self'; object-src 'none'; " +
	"frame-ancestors 'none'; base-uri 'none'; form-action 'self'"

// Shared files open in a sandbox, so an uploaded web page can't run as the app.
const fileCSP = "sandbox; default-src 'none'; img-src 'self' data:; media-src 'self'; style-src 'unsafe-inline'"

type Server struct {
	store     *Store
	hub       *Hub
	certs     *Certs
	web       fs.FS
	port      int
	maxUpload int64
	limiter   *limiter
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.page("index.html"))
	mux.HandleFunc("GET /cert", s.page("cert.html"))
	mux.Handle("GET /static/", noCache(http.FileServerFS(s.web)))
	mux.HandleFunc("GET /cert/home-clipboard.crt", s.handleCACert)

	mux.HandleFunc("GET /api/me", s.handleMe)
	mux.HandleFunc("POST /api/login", s.handleLogin)
	mux.HandleFunc("POST /api/logout", s.auth(s.handleLogout))
	mux.HandleFunc("GET /api/state", s.auth(s.handleState))
	mux.HandleFunc("GET /api/events", s.auth(s.handleEvents))
	mux.HandleFunc("POST /api/text", s.auth(s.handleText))
	mux.HandleFunc("POST /api/files", s.auth(s.handleUpload))
	mux.HandleFunc("DELETE /api/items/{id}", s.auth(s.handleDelete))
	mux.HandleFunc("POST /api/clear", s.auth(s.handleClear))
	mux.HandleFunc("PUT /api/settings", s.auth(s.handleSettings))
	mux.HandleFunc("POST /api/pin", s.auth(s.handlePIN))
	mux.HandleFunc("PUT /api/device", s.auth(s.handleRename))
	mux.HandleFunc("DELETE /api/devices/{id}", s.auth(s.handleRemoveDevice))
	mux.HandleFunc("GET /qr.svg", s.auth(s.handleQR))
	mux.HandleFunc("GET /files/{id}/{name}", s.handleFile)
	return s.guard(mux)
}

// guard turns away anything that doesn't come from the home network.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ip, ok := remoteIP(r); !ok || !isHomeIP(ip) {
			http.Error(w, "Home Clipboard only answers devices on your home network.", http.StatusForbidden)
			return
		}
		if !allowedHost(r.Host) {
			http.Error(w, "Open Home Clipboard by its IP address, for example https://192.168.1.20:8443", http.StatusMisdirectedRequest)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if o := r.Header.Get("Origin"); o != "" && o != "https://"+r.Host {
				http.Error(w, "Cross-site request refused.", http.StatusForbidden)
				return
			}
		}
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		if !strings.HasPrefix(r.URL.Path, "/files/") {
			h.Set("Content-Security-Policy", appCSP)
		}
		next.ServeHTTP(w, r)
	})
}

func remoteIP(r *http.Request) (netip.Addr, bool) {
	ap, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	return ap.Addr().Unmap().WithZone(""), true
}

var homeSuffixes = []string{".local", ".lan", ".home", ".home.arpa", ".internal", ".localdomain"}

// allowedHost accepts IP addresses and home-network names. Anything else is a
// sign of DNS rebinding: a website pointing its own name at this computer.
func allowedHost(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = h
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	if i := strings.IndexByte(host, '%'); i >= 0 {
		host = host[:i]
	}
	if _, err := netip.ParseAddr(host); err == nil {
		return true
	}
	if host == "localhost" || (host != "" && !strings.Contains(host, ".")) {
		return true
	}
	for _, suf := range homeSuffixes {
		if strings.HasSuffix(host, suf) {
			return true
		}
	}
	return false
}

func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

func (s *Server) page(name string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, err := fs.ReadFile(s.web, name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write(b)
	}
}

func (s *Server) handleCACert(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/x-x509-ca-cert")
	w.Header().Set("Content-Disposition", `attachment; filename="home-clipboard-ca.crt"`)
	w.Write(s.certs.CADER)
}

// ---- sessions ----

func (s *Server) device(r *http.Request) *Device {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}
	return s.store.DeviceByToken(c.Value)
}

type authed func(http.ResponseWriter, *http.Request, *Device)

func (s *Server) auth(h authed) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d := s.device(r)
		if d == nil {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "Sign in first.", "pin": s.store.PINEnabled()})
			return
		}
		h(w, r, d)
	}
}

func setSession(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: token, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode,
	})
}

type deviceView struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	LastSeen int64  `json:"lastSeen"`
	Online   bool   `json:"online"`
	Me       bool   `json:"me"`
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	d := s.device(r)
	if d == nil {
		writeJSON(w, http.StatusOK, map[string]any{"device": nil, "pin": s.store.PINEnabled()})
		return
	}
	c, _ := r.Cookie(sessionCookie)
	setSession(w, c.Value, 400*24*3600) // keep the device signed in while it's in use
	writeJSON(w, http.StatusOK, map[string]any{"device": deviceView{ID: d.ID, Name: d.Name, Kind: d.Kind, Me: true}})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct{ Name, Kind, PIN string }
	if !readJSON(w, r, &req, 4<<10) {
		return
	}
	ip, _ := remoteIP(r)
	if wait := s.limiter.wait(ip); wait > 0 {
		writeError(w, http.StatusTooManyRequests, fmt.Sprintf("Too many wrong PINs. Try again in %s.", roundWait(wait)))
		return
	}
	if !s.store.CheckPIN(req.PIN) {
		s.limiter.fail(ip)
		writeError(w, http.StatusUnauthorized, "That PIN isn't right.")
		return
	}
	s.limiter.reset(ip)
	token := randomHex(32)
	d, err := s.store.AddDevice(cleanName(req.Name, "Device"), cleanKind(req.Kind), token)
	if err != nil {
		serverError(w, err)
		return
	}
	setSession(w, token, 400*24*3600)
	s.hub.Broadcast()
	writeJSON(w, http.StatusOK, map[string]any{"device": deviceView{ID: d.ID, Name: d.Name, Kind: d.Kind, Me: true}})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request, d *Device) {
	s.store.RemoveDevice(d.ID)
	setSession(w, "", -1)
	s.hub.Broadcast()
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleRename(w http.ResponseWriter, r *http.Request, d *Device) {
	var req struct{ Name string }
	if !readJSON(w, r, &req, 4<<10) {
		return
	}
	if err := s.store.RenameDevice(d.ID, cleanName(req.Name, d.Name)); err != nil {
		serverError(w, err)
		return
	}
	s.hub.Broadcast()
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleRemoveDevice(w http.ResponseWriter, r *http.Request, d *Device) {
	if err := s.store.RemoveDevice(r.PathValue("id")); err != nil {
		writeError(w, http.StatusNotFound, "That device is already signed out.")
		return
	}
	s.hub.Broadcast()
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handlePIN(w http.ResponseWriter, r *http.Request, d *Device) {
	var req struct{ Current, New string }
	if !readJSON(w, r, &req, 4<<10) {
		return
	}
	ip, _ := remoteIP(r)
	if wait := s.limiter.wait(ip); wait > 0 {
		writeError(w, http.StatusTooManyRequests, fmt.Sprintf("Too many wrong PINs. Try again in %s.", roundWait(wait)))
		return
	}
	if !s.store.CheckPIN(req.Current) {
		s.limiter.fail(ip)
		writeError(w, http.StatusForbidden, "Your current PIN isn't right.")
		return
	}
	s.limiter.reset(ip)
	if req.New != "" && !regexp.MustCompile(`^[0-9]{4,12}$`).MatchString(req.New) {
		writeError(w, http.StatusBadRequest, "Use 4 to 12 digits for the PIN.")
		return
	}
	if err := s.store.SetPIN(req.New); err != nil {
		serverError(w, err)
		return
	}
	s.hub.Broadcast()
	writeJSON(w, http.StatusOK, map[string]any{"pin": req.New != ""})
}

// ---- state and live updates ----

func (s *Server) handleState(w http.ResponseWriter, r *http.Request, d *Device) {
	online := s.hub.Online()
	var devices []deviceView
	for _, dv := range s.store.Devices() {
		devices = append(devices, deviceView{
			ID: dv.ID, Name: dv.Name, Kind: dv.Kind, LastSeen: dv.LastSeen,
			Online: online[dv.ID], Me: dv.ID == d.ID,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"me":      d.ID,
		"items":   s.store.Items(),
		"devices": devices,
		"keep":    s.store.Keep(),
		"pin":     s.store.PINEnabled(),
		"url":     s.publicURL(r),
		"used":    s.store.Used(),
		"free":    diskFree(s.store.dir),
	})
}

// publicURL is the address other devices should open. A visit through
// localhost gets the computer's home-network address instead.
func (s *Server) publicURL(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	ip, err := netip.ParseAddr(strings.Trim(host, "[]"))
	if host != "localhost" && !(err == nil && ip.IsLoopback()) {
		return "https://" + r.Host
	}
	if ips := LANAddrs(true); len(ips) > 0 {
		return hostURL(ips[0].String(), s.port)
	}
	return "https://" + r.Host
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request, d *Device) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	rc := http.NewResponseController(w)
	ch := s.hub.Join(d.ID)
	defer func() {
		s.hub.Leave(ch)
		s.hub.Broadcast()
	}()
	s.hub.Broadcast()
	fmt.Fprint(w, "retry: 3000\n\n")
	rc.Flush()
	ping := time.NewTicker(25 * time.Second)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
			fmt.Fprint(w, "data: change\n\n")
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
		}
		if err := rc.Flush(); err != nil {
			return
		}
	}
}

// ---- items ----

func (s *Server) handleText(w http.ResponseWriter, r *http.Request, d *Device) {
	var req struct{ Text string }
	if !readJSON(w, r, &req, maxTextMessage+1024) {
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		writeError(w, http.StatusBadRequest, "The message is empty.")
		return
	}
	if !utf8.ValidString(req.Text) {
		writeError(w, http.StatusBadRequest, "The message isn't valid text.")
		return
	}
	it := newItem(d, "text")
	it.Text = req.Text
	if err := s.store.AddItems(it); err != nil {
		serverError(w, err)
		return
	}
	s.hub.Broadcast()
	writeJSON(w, http.StatusOK, it)
}

func newItem(d *Device, kind string) *Item {
	return &Item{
		ID: randomHex(12), Kind: kind, DeviceID: d.ID, DeviceName: d.Name, DeviceKind: d.Kind,
		Created: time.Now().UnixMilli(),
	}
}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request, d *Device) {
	r.Body = http.MaxBytesReader(w, r.Body, s.maxUpload)
	mr, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "No files were sent.")
		return
	}
	var added []*Item
	fail := func(status int, msg string) {
		for _, it := range added {
			os.Remove(s.store.FilePath(it.ID))
		}
		writeError(w, status, msg)
	}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			fail(uploadErrStatus(err), uploadErrMsg(err, s.maxUpload))
			return
		}
		if part.FileName() == "" {
			part.Close()
			continue
		}
		it, err := s.saveUpload(part, d)
		part.Close()
		if err != nil {
			fail(uploadErrStatus(err), uploadErrMsg(err, s.maxUpload))
			return
		}
		added = append(added, it)
	}
	if len(added) == 0 {
		writeError(w, http.StatusBadRequest, "No files were sent.")
		return
	}
	if err := s.store.AddItems(added...); err != nil {
		fail(http.StatusInternalServerError, "Couldn't save the files.")
		return
	}
	s.hub.Broadcast()
	writeJSON(w, http.StatusOK, added)
}

func uploadErrStatus(err error) int {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return http.StatusRequestEntityTooLarge
	}
	return http.StatusBadRequest
}

func uploadErrMsg(err error, limit int64) string {
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return fmt.Sprintf("That's more than the %s upload limit.", humanSize(limit))
	}
	log.Printf("upload: %v", err)
	return "The upload didn't finish. Try again."
}

func (s *Server) saveUpload(part io.Reader, d *Device) (*Item, error) {
	it := newItem(d, "file")
	tmp := s.store.TempPath(it.ID)
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return nil, err
	}
	head := make([]byte, 8<<10)
	n, err := io.ReadFull(part, head)
	head = head[:n]
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		f.Close()
		os.Remove(tmp)
		return nil, err
	}
	rest, err := io.Copy(f, io.MultiReader(bytes.NewReader(head), part))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return nil, err
	}
	if err := os.Rename(tmp, s.store.FilePath(it.ID)); err != nil {
		os.Remove(tmp)
		return nil, err
	}

	if mp, ok := part.(interface{ FileName() string }); ok {
		it.Name = cleanFileName(mp.FileName())
	}
	it.Size = rest
	it.Mime = mime.TypeByExtension(strings.ToLower(filepath.Ext(it.Name)))
	if it.Mime == "" {
		it.Mime = http.DetectContentType(head)
	}
	it.Mime, _, _ = strings.Cut(it.Mime, ";")
	switch {
	case isImage(it.Mime):
		it.Kind = "image"
	case it.Size <= maxTextFile && looksLikeText(head) && !isPDF(it.Mime, head):
		it.Kind = "textfile"
		if it.Size <= inlineText {
			b, err := os.ReadFile(s.store.FilePath(it.ID))
			if err == nil && utf8.Valid(b) {
				it.Text = string(b)
				break
			}
		}
		it.Text, it.Truncated = preview(head), true
	}
	return it, nil
}

func isImage(m string) bool {
	switch m {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/avif", "image/bmp", "image/svg+xml":
		return true
	}
	return false
}

// Some PDFs are plain ASCII inside, but they are still documents, not text.
func isPDF(m string, head []byte) bool {
	return m == "application/pdf" || bytes.HasPrefix(head, []byte("%PDF-"))
}

func looksLikeText(head []byte) bool {
	if len(head) == 0 || bytes.IndexByte(head, 0) >= 0 {
		return false
	}
	for cut := 0; cut < 4 && cut < len(head); cut++ { // the sample may end mid-character
		if utf8.Valid(head[:len(head)-cut]) {
			return true
		}
	}
	return false
}

func preview(head []byte) string {
	for !utf8.Valid(head) && len(head) > 0 {
		head = head[:len(head)-1]
	}
	runes := []rune(string(head))
	if len(runes) > previewChars {
		runes = runes[:previewChars]
	}
	return string(runes)
}

func (s *Server) handleFile(w http.ResponseWriter, r *http.Request) {
	if s.device(r) == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	it, ok := s.store.Item(r.PathValue("id"))
	if !ok || it.Kind == "text" {
		http.Error(w, "This item was deleted.", http.StatusNotFound)
		return
	}
	f, err := os.Open(s.store.FilePath(it.ID))
	if err != nil {
		http.Error(w, "This file is missing from the data folder.", http.StatusNotFound)
		return
	}
	defer f.Close()

	ctype, disp := it.Mime, "attachment"
	if !r.URL.Query().Has("download") {
		switch {
		case it.Kind == "textfile":
			ctype, disp = "text/plain; charset=utf-8", "inline"
		case it.Kind == "image", ctype == "application/pdf",
			strings.HasPrefix(ctype, "video/"), strings.HasPrefix(ctype, "audio/"):
			disp = "inline"
		}
	}
	if ctype == "" {
		ctype = "application/octet-stream"
	}
	h := w.Header()
	h.Set("Content-Type", ctype)
	h.Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": it.Name}))
	h.Set("Cache-Control", "private, max-age=31536000, immutable")
	if ctype != "application/pdf" { // browsers refuse to show PDFs in a sandbox
		h.Set("Content-Security-Policy", fileCSP)
	}
	http.ServeContent(w, r, "", time.UnixMilli(it.Created), f)
}

func (s *Server) handleDelete(w http.ResponseWriter, r *http.Request, d *Device) {
	id := r.PathValue("id")
	n, err := s.store.RemoveItems(func(it *Item) bool { return it.ID == id })
	if err != nil {
		serverError(w, err)
		return
	}
	if n > 0 {
		s.hub.Broadcast()
	}
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleClear(w http.ResponseWriter, r *http.Request, d *Device) {
	if _, err := s.store.RemoveItems(func(*Item) bool { return true }); err != nil {
		serverError(w, err)
		return
	}
	s.hub.Broadcast()
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request, d *Device) {
	var req struct{ Keep string }
	if !readJSON(w, r, &req, 4<<10) {
		return
	}
	if err := s.store.SetKeep(req.Keep); err != nil {
		writeError(w, http.StatusBadRequest, "Unknown setting.")
		return
	}
	s.expire()
	s.hub.Broadcast()
	writeJSON(w, http.StatusOK, map[string]any{})
}

func (s *Server) expire() {
	keep := keepDurations[s.store.Keep()]
	if keep == 0 {
		return
	}
	cutoff := time.Now().Add(-keep).UnixMilli()
	if n, _ := s.store.RemoveItems(func(it *Item) bool { return it.Created < cutoff }); n > 0 {
		s.hub.Broadcast()
	}
}

func (s *Server) expireLoop() {
	for {
		s.expire()
		time.Sleep(10 * time.Minute)
	}
}

func (s *Server) handleQR(w http.ResponseWriter, r *http.Request, d *Device) {
	code, err := qr.Encode(s.publicURL(r), qr.M)
	if err != nil {
		serverError(w, err)
		return
	}
	var path strings.Builder
	for y := 0; y < code.Size; y++ {
		for x := 0; x < code.Size; x++ {
			if code.Black(x, y) {
				fmt.Fprintf(&path, "M%d %dh1v1h-1z", x+4, y+4)
			}
		}
	}
	n := code.Size + 8
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "no-cache")
	fmt.Fprintf(w, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %d %d" shape-rendering="crispEdges">`+
		`<rect width="%d" height="%d" fill="#fff"/><path fill="#15181E" d="%s"/></svg>`, n, n, n, n, path.String())
}

// ---- live update hub ----

type Hub struct {
	mu      sync.Mutex
	clients map[chan struct{}]string // channel → device ID
}

func NewHub() *Hub { return &Hub{clients: map[chan struct{}]string{}} }

func (h *Hub) Join(deviceID string) chan struct{} {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	h.clients[ch] = deviceID
	h.mu.Unlock()
	return ch
}

func (h *Hub) Leave(ch chan struct{}) {
	h.mu.Lock()
	delete(h.clients, ch)
	h.mu.Unlock()
}

func (h *Hub) Broadcast() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.clients {
		select {
		case ch <- struct{}{}:
		default: // a change is already queued for this device
		}
	}
}

func (h *Hub) Online() map[string]bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := map[string]bool{}
	for _, id := range h.clients {
		m[id] = true
	}
	return m
}

// ---- PIN guessing limits ----

type limiter struct {
	mu sync.Mutex
	m  map[netip.Prefix]*strikes
}

type strikes struct {
	n     int
	until time.Time
}

func newLimiter() *limiter { return &limiter{m: map[netip.Prefix]*strikes{}} }

// key groups IPv6 addresses by network, so changing addresses doesn't help.
func limitKey(ip netip.Addr) netip.Prefix {
	bits := 32
	if ip.Is6() {
		bits = 64
	}
	p, _ := ip.Prefix(bits)
	return p
}

func (l *limiter) wait(ip netip.Addr) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if s := l.m[limitKey(ip)]; s != nil {
		return time.Until(s.until)
	}
	return 0
}

// fail allows 5 tries, then makes each further wrong PIN wait twice as long.
func (l *limiter) fail(ip netip.Addr) {
	l.mu.Lock()
	defer l.mu.Unlock()
	k := limitKey(ip)
	s := l.m[k]
	if s == nil {
		s = &strikes{}
		l.m[k] = s
	}
	s.n++
	if s.n >= 5 {
		d := 30 * time.Second << min(s.n-5, 7)
		s.until = time.Now().Add(min(d, time.Hour))
	}
}

func (l *limiter) reset(ip netip.Addr) {
	l.mu.Lock()
	delete(l.m, limitKey(ip))
	l.mu.Unlock()
}

func roundWait(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%d seconds", int(d.Seconds())+1)
	}
	return fmt.Sprintf("%d minutes", int(d.Minutes())+1)
}

// ---- helpers ----

func readJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit)).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "That request didn't make sense.")
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func serverError(w http.ResponseWriter, err error) {
	log.Printf("error: %v", err)
	writeError(w, http.StatusInternalServerError, "Something went wrong on the server. Check its window for details.")
}

func cleanName(name, fallback string) string {
	name = strings.Join(strings.Fields(name), " ")
	if r := []rune(name); len(r) > 40 {
		name = string(r[:40])
	}
	if name == "" {
		return fallback
	}
	return name
}

func cleanKind(k string) string {
	switch k {
	case "phone", "tablet", "desktop":
		return k
	}
	return "desktop"
}

func cleanFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, name)
	if name == "" || name == "." || name == "/" {
		return "file"
	}
	if r := []rune(name); len(r) > 200 {
		ext := filepath.Ext(name)
		name = string(r[:200-len([]rune(ext))]) + ext
	}
	return name
}

func humanSize(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%.0f MB", float64(n)/(1<<20))
	}
	return fmt.Sprintf("%d KB", n>>10)
}
