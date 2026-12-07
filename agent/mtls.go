package agent

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

const (
	caCertFile  = "ca.crt"
	caKeyFile   = "ca.key"
	clientsFile = "clients.json"
)

var clientNameRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,63}$`)

// ClientRec is one issued client certificate in the registry.
type ClientRec struct {
	Name    string    `json:"name"`
	Serial  string    `json:"serial"`
	Issued  time.Time `json:"issued"`
	Expires time.Time `json:"expires"`
	Revoked bool      `json:"revoked"`
}

func readPEM(path, typ string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	blk, _ := pem.Decode(b)
	if blk == nil || blk.Type != typ {
		return nil, fmt.Errorf("%s: invalid PEM", path)
	}
	return blk.Bytes, nil
}

// ensureCA loads the client-certificate CA, creating it on first use.
// Whoever holds ca.key can mint client certificates: protect it like the token.
func ensureCA(dir string) (*x509.Certificate, *ecdsa.PrivateKey, error) {
	certPath, keyPath := filepath.Join(dir, caCertFile), filepath.Join(dir, caKeyFile)
	if _, err := os.Stat(certPath); err == nil {
		der, err := readPEM(certPath, "CERTIFICATE")
		if err != nil {
			return nil, nil, err
		}
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return nil, nil, err
		}
		kder, err := readPEM(keyPath, "EC PRIVATE KEY")
		if err != nil {
			return nil, nil, err
		}
		key, err := x509.ParseECPrivateKey(kder)
		return cert, key, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          randSerial(),
		Subject:               pkix.Name{CommonName: "Droxy Agent Client CA", Organization: []string{"Droxy"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		IsCA:                  true,
		BasicConstraintsValid: true,
		MaxPathLenZero:        true,
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	kder, _ := x509.MarshalECPrivateKey(key)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644); err != nil {
		return nil, nil, err
	}
	if err := os.WriteFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder}), 0o600); err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	return cert, key, err
}

func randSerial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	return n.Add(n, big.NewInt(1))
}

func loadClients(dir string) ([]ClientRec, error) {
	b, err := os.ReadFile(filepath.Join(dir, clientsFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var recs []ClientRec
	return recs, json.Unmarshal(b, &recs)
}

func saveClients(dir string, recs []ClientRec) error {
	b, _ := json.MarshalIndent(recs, "", "  ")
	return os.WriteFile(filepath.Join(dir, clientsFile), b, 0o600)
}

// IssueClient creates a client certificate and returns a PEM bundle (certificate + private key).
func IssueClient(s Settings, name string, days int) ([]byte, error) {
	if !clientNameRe.MatchString(name) {
		return nil, errors.New("invalid client name (letters, digits, . _ -)")
	}
	if days < 1 || days > 3650 {
		return nil, errors.New("days must be 1..3650")
	}
	recs, err := loadClients(s.DataDir)
	if err != nil {
		return nil, err
	}
	for _, r := range recs {
		if r.Name == name && !r.Revoked {
			return nil, fmt.Errorf("client %q already exists; revoke it first", name)
		}
	}
	caCert, caKey, err := ensureCA(s.DataDir)
	if err != nil {
		return nil, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: randSerial(),
		Subject:      pkix.Name{CommonName: name, Organization: []string{"Droxy client"}},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.AddDate(0, 0, days),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, caCert, &key.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	kder, _ := x509.MarshalECPrivateKey(key)
	recs = append(recs, ClientRec{Name: name, Serial: tmpl.SerialNumber.Text(16), Issued: now, Expires: tmpl.NotAfter})
	if err := saveClients(s.DataDir, recs); err != nil {
		return nil, err
	}
	out := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	return append(out, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: kder})...), nil
}

// RevokeClient marks every certificate issued under name as revoked (takes effect immediately).
func RevokeClient(s Settings, name string) error {
	recs, err := loadClients(s.DataDir)
	if err != nil {
		return err
	}
	found := false
	for i := range recs {
		if recs[i].Name == name && !recs[i].Revoked {
			recs[i].Revoked, found = true, true
		}
	}
	if !found {
		return fmt.Errorf("no active client named %q", name)
	}
	return saveClients(s.DataDir, recs)
}

// clientAllowed reports whether a serial is a known, non-revoked client certificate.
// The registry is read on every handshake so revocation is immediate, without restarts.
func clientAllowed(dir string, serial *big.Int) bool {
	recs, err := loadClients(dir)
	if err != nil {
		return false
	}
	want := serial.Text(16)
	for _, r := range recs {
		if r.Serial == want {
			return !r.Revoked
		}
	}
	return false
}

// clientCAPool returns the pool used to verify client certificates.
func clientCAPool(dir string) (*x509.CertPool, error) {
	ca, _, err := ensureCA(dir)
	if err != nil {
		return nil, err
	}
	p := x509.NewCertPool()
	p.AddCert(ca)
	return p, nil
}
