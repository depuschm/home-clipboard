package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Certs holds a small certificate authority that lives only in the data
// folder, and a server certificate it signs. Installing the authority on a
// device removes the browser warning. The authority is name-constrained, so
// it can only vouch for home-network addresses, never for real websites.
type Certs struct {
	dir    string
	ca     *x509.Certificate
	caKey  *ecdsa.PrivateKey
	CADER  []byte
	mu     sync.Mutex
	leaf   *tls.Certificate
	leafIP []netip.Addr
}

var privateRanges = []string{
	"10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "127.0.0.0/8", "169.254.0.0/16",
	"fc00::/7", "fe80::/10", "::1/128",
}

var privateDomains = []string{"localhost", "local", "lan", "home", "home.arpa", "internal"}

func LoadCerts(dir string) (*Certs, error) {
	c := &Certs{dir: dir}
	if err := c.loadOrCreateCA(); err != nil {
		return nil, err
	}
	if err := c.loadOrCreateLeaf(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Certs) loadOrCreateCA() error {
	certPath, keyPath := filepath.Join(c.dir, "ca.crt"), filepath.Join(c.dir, "ca.key")
	if cert, key, err := readPair(certPath, keyPath); err == nil && time.Until(cert.NotAfter) > 0 {
		c.ca, c.caKey, c.CADER = cert, key, cert.Raw
		return nil
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	var ranges []*net.IPNet
	for _, r := range privateRanges {
		_, n, _ := net.ParseCIDR(r)
		ranges = append(ranges, n)
	}
	name := "Home Clipboard CA"
	if h := hostLabel(); h != "" {
		name += " (" + h + ")"
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: name, Organization: []string{"Home Clipboard"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
		PermittedDNSDomains:   privateDomains,
		PermittedIPRanges:     ranges,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	if err := writePair(certPath, keyPath, der, key); err != nil {
		return err
	}
	c.ca, _ = x509.ParseCertificate(der)
	c.caKey, c.CADER = key, der
	return nil
}

func (c *Certs) loadOrCreateLeaf() error {
	certPath, keyPath := filepath.Join(c.dir, "server.crt"), filepath.Join(c.dir, "server.key")
	want := leafIPs(nil)
	if cert, key, err := readPair(certPath, keyPath); err == nil &&
		time.Until(cert.NotAfter) > 30*24*time.Hour &&
		cert.CheckSignatureFrom(c.ca) == nil &&
		coversAll(cert, want) {
		c.setLeaf(cert, key)
		return nil
	}
	return c.issueLeaf(want)
}

func (c *Certs) issueLeaf(ips []netip.Addr) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	dns := []string{"localhost"}
	if h := hostLabel(); h != "" {
		dns = append(dns, h+".local")
	}
	var netIPs []net.IP
	for _, ip := range ips {
		netIPs = append(netIPs, net.IP(ip.AsSlice()))
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: "Home Clipboard"},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.AddDate(0, 0, 397), // the longest phones accept
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dns,
		IPAddresses:  netIPs,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, c.ca, &key.PublicKey, c.caKey)
	if err != nil {
		return err
	}
	if err := writePair(filepath.Join(c.dir, "server.crt"), filepath.Join(c.dir, "server.key"), der, key); err != nil {
		return err
	}
	cert, _ := x509.ParseCertificate(der)
	c.setLeaf(cert, key)
	return nil
}

func (c *Certs) setLeaf(cert *x509.Certificate, key *ecdsa.PrivateKey) {
	c.leaf = &tls.Certificate{Certificate: [][]byte{cert.Raw, c.CADER}, PrivateKey: key, Leaf: cert}
	c.leafIP = nil
	for _, ip := range cert.IPAddresses {
		if a, ok := netip.AddrFromSlice(ip); ok {
			c.leafIP = append(c.leafIP, a.Unmap())
		}
	}
}

// GetCertificate re-issues the server certificate when a device reaches this
// computer on an address the certificate doesn't cover yet (say the router
// handed out a new IP), so trusted devices never see a warning.
func (c *Certs) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if hello.Conn != nil {
		if ap, err := netip.ParseAddrPort(hello.Conn.LocalAddr().String()); err == nil {
			ip := ap.Addr().Unmap().WithZone("")
			if isHomeIP(ip) && !ip.IsLinkLocalUnicast() && !slices.Contains(c.leafIP, ip) {
				if err := c.issueLeaf(leafIPs([]netip.Addr{ip})); err != nil {
					return nil, err
				}
			}
		}
	}
	return c.leaf, nil
}

func coversAll(cert *x509.Certificate, ips []netip.Addr) bool {
	for _, ip := range ips {
		if !slices.ContainsFunc(cert.IPAddresses, func(n net.IP) bool { return n.Equal(net.IP(ip.AsSlice())) }) {
			return false
		}
	}
	return true
}

func leafIPs(extra []netip.Addr) []netip.Addr {
	ips := append([]netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1")}, LANAddrs(false)...)
	for _, ip := range extra {
		if !slices.Contains(ips, ip) {
			ips = append(ips, ip)
		}
	}
	return ips
}

// LANAddrs lists this computer's home-network addresses. With preferred set,
// only IPv4 addresses on real network adapters are returned, best first.
func LANAddrs(preferred bool) []netip.Addr {
	ifaces, _ := net.Interfaces()
	var out []netip.Addr
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		if preferred && isVirtualAdapter(ifc.Name) {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(n.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			if !ip.IsPrivate() || (preferred && !ip.Is4()) {
				continue
			}
			out = append(out, ip)
		}
	}
	if preferred {
		rank := func(ip netip.Addr) int {
			switch b := ip.As4(); {
			case b[0] == 192:
				return 0
			case b[0] == 10:
				return 1
			}
			return 2
		}
		slices.SortStableFunc(out, func(a, b netip.Addr) int { return rank(a) - rank(b) })
	}
	return out
}

var virtualAdapter = regexp.MustCompile(`(?i)docker|veth|^br-|virbr|vmnet|vbox|virtualbox|vmware|vethernet|hyper-v|wsl|tailscale|zerotier|^zt|utun|^tun|^tap|wireguard|^wg`)

func isVirtualAdapter(name string) bool { return virtualAdapter.MatchString(name) }

// isHomeIP reports whether ip belongs to a home network (or this computer).
func isHomeIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
}

func hostLabel() string {
	h, _ := os.Hostname()
	h = strings.ToLower(strings.SplitN(h, ".", 2)[0])
	h = regexp.MustCompile(`[^a-z0-9-]+`).ReplaceAllString(h, "-")
	return strings.Trim(h, "-")
}

func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 126))
	if err != nil {
		panic(err)
	}
	return n
}

func readPair(certPath, keyPath string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	certPEM, err := os.ReadFile(certPath)
	if err != nil {
		return nil, nil, err
	}
	keyPEM, err := os.ReadFile(keyPath)
	if err != nil {
		return nil, nil, err
	}
	cb, _ := pem.Decode(certPEM)
	kb, _ := pem.Decode(keyPEM)
	if cb == nil || kb == nil {
		return nil, nil, errors.New("bad PEM")
	}
	cert, err := x509.ParseCertificate(cb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	k, err := x509.ParsePKCS8PrivateKey(kb.Bytes)
	if err != nil {
		return nil, nil, err
	}
	key, ok := k.(*ecdsa.PrivateKey)
	if !ok {
		return nil, nil, fmt.Errorf("unexpected key type %T", k)
	}
	return cert, key, nil
}

func writePair(certPath, keyPath string, der []byte, key *ecdsa.PrivateKey) error {
	kb, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kb}), 0o600); err != nil {
		return err
	}
	return os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
}
