// Home Clipboard: share text and files between your own devices on your home network.
package main

import (
	"crypto/rand"
	"crypto/tls"
	"embed"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

//go:embed web
var webFiles embed.FS

func main() {
	port := flag.Int("port", 8443, "port to listen on")
	dataDir := flag.String("data", "home-clipboard-data", "folder for messages, files, settings and certificates")
	maxUploadMB := flag.Int64("max-upload", 4096, "largest upload allowed, in MB")
	resetPIN := flag.Bool("reset-pin", false, "set a new random PIN and print it")
	flag.Parse()

	dir, err := filepath.Abs(*dataDir)
	if err != nil {
		log.Fatal(err)
	}
	store, isNew, err := OpenStore(dir)
	if err != nil {
		log.Fatalf("Could not open the data folder %s: %v", dir, err)
	}

	newPIN := ""
	if isNew || *resetPIN {
		newPIN = randomPIN()
		if err := store.SetPIN(newPIN); err != nil {
			log.Fatal(err)
		}
	}

	certs, err := LoadCerts(dir)
	if err != nil {
		log.Fatalf("Could not set up the HTTPS certificate: %v", err)
	}

	web, _ := fs.Sub(webFiles, "web")
	srv := &Server{
		store:     store,
		hub:       NewHub(),
		certs:     certs,
		web:       web,
		port:      *port,
		maxUpload: *maxUploadMB << 20,
		limiter:   newLimiter(),
	}
	go srv.expireLoop()

	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", *port))
	if err != nil {
		if errors.Is(err, syscall.EADDRINUSE) {
			log.Fatalf("Port %d is already in use. Is Home Clipboard already running? Or start it with -port 8444.", *port)
		}
		log.Fatal(err)
	}

	hs := &http.Server{
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       2 * time.Minute,
		TLSConfig: &tls.Config{
			MinVersion:     tls.VersionTLS12,
			GetCertificate: certs.GetCertificate,
		},
		ErrorLog: log.New(quietTLSErrors{}, "", 0),
	}

	printBanner(*port, dir, newPIN, store.PINEnabled())
	log.Fatal(hs.ServeTLS(ln, "", ""))
}

func printBanner(port int, dir, newPIN string, pinOn bool) {
	fmt.Println()
	fmt.Println("  Home Clipboard is running.")
	fmt.Println()
	fmt.Println("  Open it on your phone or computer (they must be on your home Wi-Fi):")
	ips := LANAddrs(true)
	if len(ips) == 0 {
		fmt.Println("    (no home-network address found: is this computer connected to your router?)")
	}
	for _, ip := range ips {
		fmt.Printf("    %s\n", hostURL(ip.String(), port))
	}
	fmt.Printf("  On this computer you can also use https://localhost:%d\n", port)
	fmt.Println()
	switch {
	case newPIN != "":
		fmt.Printf("  Your PIN: %s   (change it in Settings > Security)\n", newPIN)
	case pinOn:
		fmt.Println("  PIN: on. Forgot it? Restart with -reset-pin to get a new one.")
	default:
		fmt.Println("  PIN: off. Anyone on your Wi-Fi can open it.")
	}
	fmt.Println()
	fmt.Println("  The first visit shows a security warning. That's expected: continue to the site.")
	fmt.Println("  To remove the warning for good, open /cert on each device and follow the steps.")
	fmt.Println()
	fmt.Printf("  Data folder: %s\n", dir)
	fmt.Println("  Press Ctrl+C to stop.")
	fmt.Println()
}

func hostURL(host string, port int) string {
	return "https://" + net.JoinHostPort(host, fmt.Sprint(port))
}

// quietTLSErrors hides the "TLS handshake error" lines browsers cause while
// the certificate isn't trusted yet; they are noise, not problems.
type quietTLSErrors struct{}

func (quietTLSErrors) Write(p []byte) (int, error) {
	if strings.Contains(string(p), "TLS handshake error") {
		return len(p), nil
	}
	return os.Stderr.Write(p)
}

func randomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func randomPIN() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		panic(err)
	}
	return fmt.Sprintf("%06d", n.Int64())
}
