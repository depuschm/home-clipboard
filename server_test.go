package main

import (
	"bytes"
	"crypto/x509"
	"encoding/json"
	"io/fs"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func newTestServer(t *testing.T, pin string) *Server {
	t.Helper()
	dir := t.TempDir()
	store, _, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SetPIN(pin); err != nil {
		t.Fatal(err)
	}
	certs, err := LoadCerts(dir)
	if err != nil {
		t.Fatal(err)
	}
	web, _ := fs.Sub(webFiles, "web")
	return &Server{store: store, hub: NewHub(), certs: certs, web: web, port: 8443, maxUpload: 1 << 20, limiter: newLimiter()}
}

type client struct {
	t      *testing.T
	h      http.Handler
	cookie *http.Cookie
	remote string
}

func (c *client) do(method, path string, body []byte, header map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "https://192.168.1.20:8443"+path, bytes.NewReader(body))
	req.RemoteAddr = c.remote
	for k, v := range header {
		req.Header.Set(k, v)
	}
	if c.cookie != nil {
		req.AddCookie(c.cookie)
	}
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, req)
	return rec
}

func (c *client) json(method, path string, v any) *httptest.ResponseRecorder {
	b, _ := json.Marshal(v)
	return c.do(method, path, b, map[string]string{"Content-Type": "application/json"})
}

func (c *client) login(pin string) {
	c.t.Helper()
	rec := c.json("POST", "/api/login", map[string]string{"name": "Test phone", "kind": "phone", "pin": pin})
	if rec.Code != 200 {
		c.t.Fatalf("login: %d %s", rec.Code, rec.Body)
	}
	for _, ck := range rec.Result().Cookies() {
		if ck.Name == sessionCookie {
			c.cookie = ck
		}
	}
	if c.cookie == nil || !c.cookie.HttpOnly || !c.cookie.Secure {
		c.t.Fatalf("session cookie missing or not locked down: %+v", c.cookie)
	}
}

func TestAllowedHost(t *testing.T) {
	for host, want := range map[string]bool{
		"192.168.1.20:8443": true, "[fd00::1]:8443": true, "localhost:8443": true,
		"desktop:8443": true, "desktop.local:8443": true, "nas.home.arpa": true,
		"evil.example.com:8443": false, "192.168.1.20.nip.io:8443": false,
	} {
		if got := allowedHost(host); got != want {
			t.Errorf("allowedHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestOnlyHomeNetwork(t *testing.T) {
	h := newTestServer(t, "1234").Routes()
	for remote, want := range map[string]int{
		"8.8.8.8:5000": 403, "100.64.1.1:5000": 403, "[2001:db8::1]:5000": 403,
		"192.168.1.7:5000": 200, "10.0.0.3:5000": 200, "127.0.0.1:5000": 200, "[fe80::1]:5000": 200,
	} {
		c := &client{t: t, h: h, remote: remote}
		if got := c.do("GET", "/", nil, nil).Code; got != want {
			t.Errorf("visit from %s: got %d, want %d", remote, got, want)
		}
	}
}

func TestPINAndLimits(t *testing.T) {
	h := newTestServer(t, "4321").Routes()
	c := &client{t: t, h: h, remote: "192.168.1.7:5000"}
	if got := c.do("GET", "/api/state", nil, nil).Code; got != 401 {
		t.Fatalf("state without signing in: %d", got)
	}
	for i := 0; i < 5; i++ {
		if got := c.json("POST", "/api/login", map[string]string{"name": "x", "pin": "0000"}).Code; got != 401 {
			t.Fatalf("wrong PIN %d: got %d", i, got)
		}
	}
	if got := c.json("POST", "/api/login", map[string]string{"name": "x", "pin": "4321"}).Code; got != 429 {
		t.Fatalf("after 5 wrong PINs even the right one should wait, got %d", got)
	}
	other := &client{t: t, h: h, remote: "192.168.1.8:5000"}
	other.login("4321")
	if got := other.do("GET", "/api/state", nil, nil).Code; got != 200 {
		t.Fatalf("state after signing in: %d", got)
	}
}

func TestCrossSiteRefused(t *testing.T) {
	h := newTestServer(t, "").Routes()
	c := &client{t: t, h: h, remote: "192.168.1.7:5000"}
	c.login("")
	rec := c.do("POST", "/api/text", []byte(`{"text":"hi"}`), map[string]string{"Origin": "https://evil.example.com"})
	if rec.Code != 403 {
		t.Fatalf("cross-site post: got %d", rec.Code)
	}
}

func TestShareTextAndFiles(t *testing.T) {
	h := newTestServer(t, "").Routes()
	c := &client{t: t, h: h, remote: "192.168.1.7:5000"}
	c.login("")

	if rec := c.json("POST", "/api/text", map[string]string{"text": "oat milk, lemons"}); rec.Code != 200 {
		t.Fatalf("text: %d %s", rec.Code, rec.Body)
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	add := func(name string, data []byte) {
		w, _ := mw.CreateFormFile("file", name)
		w.Write(data)
	}
	png := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 64))
	add("notes.md", []byte("# Trip\n- passport\n"))
	add("photo.png", png)
	add("page.html", []byte("<script>alert(1)</script>"))
	add("data.bin", []byte{0, 1, 2, 3})
	add("ticket.pdf", []byte("%PDF-1.4\n1 0 obj<</Type/Catalog>>endobj\n%%EOF\n"))
	mw.Close()
	rec := c.do("POST", "/api/files", body.Bytes(), map[string]string{"Content-Type": mw.FormDataContentType()})
	if rec.Code != 200 {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	var items []Item
	json.Unmarshal(rec.Body.Bytes(), &items)
	kinds := map[string]string{}
	ids := map[string]string{}
	for _, it := range items {
		kinds[it.Name], ids[it.Name] = it.Kind, it.ID
	}
	want := map[string]string{"notes.md": "textfile", "photo.png": "image", "page.html": "textfile", "data.bin": "file", "ticket.pdf": "file"}
	for name, kind := range want {
		if kinds[name] != kind {
			t.Errorf("%s: kind %q, want %q", name, kinds[name], kind)
		}
	}

	// An uploaded web page must never run as part of the app.
	rec = c.do("GET", "/files/"+ids["page.html"]+"/page.html", nil, nil)
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
		t.Errorf("html shown as %q", ct)
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.HasPrefix(csp, "sandbox") {
		t.Errorf("html served without sandbox: %q", csp)
	}
	rec = c.do("GET", "/files/"+ids["photo.png"]+"/photo.png?download", nil, nil)
	if d := rec.Header().Get("Content-Disposition"); !strings.HasPrefix(d, "attachment") {
		t.Errorf("download disposition %q", d)
	}
	if !bytes.Equal(rec.Body.Bytes(), png) {
		t.Errorf("downloaded image differs")
	}

	var st struct{ Items []Item }
	json.Unmarshal(c.do("GET", "/api/state", nil, nil).Body.Bytes(), &st)
	if len(st.Items) != 6 || st.Items[len(st.Items)-1].Text != "oat milk, lemons" {
		t.Fatalf("state has %d items", len(st.Items))
	}

	if rec := c.do("DELETE", "/api/items/"+ids["data.bin"], nil, nil); rec.Code != 200 {
		t.Fatalf("delete: %d", rec.Code)
	}
	if rec := c.do("GET", "/files/"+ids["data.bin"]+"/data.bin", nil, nil); rec.Code != 404 {
		t.Fatalf("deleted file still served: %d", rec.Code)
	}
}

func TestCertificate(t *testing.T) {
	s := newTestServer(t, "")
	ca, err := x509.ParseCertificate(s.certs.CADER)
	if err != nil {
		t.Fatal(err)
	}
	if len(ca.PermittedDNSDomains) == 0 || len(ca.PermittedIPRanges) == 0 {
		t.Fatal("CA is not limited to home-network names")
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	leaf := s.certs.leaf.Leaf
	for _, name := range []string{"127.0.0.1", "localhost"} {
		if _, err := leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: pool}); err != nil {
			t.Errorf("certificate not valid for %s: %v", name, err)
		}
	}
	if !coversAll(leaf, LANAddrs(false)) {
		t.Errorf("certificate misses one of this computer's addresses %v", LANAddrs(false))
	}
}
