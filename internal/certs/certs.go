// Package certs makes a site's login certificates: its own root CA, restricted to *.actual.battle.net, and the
// login server's (bnetserver's) certificate for trinity.actual.battle.net, signed by it. It writes the same files as
// ForeverCore's docker/scripts/gen-certs.sh, under the site folder:
//
//	certs/forever.cert.pem          the server certificate and the CA: the forever-certs Secret, for bnetserver
//	certs/forever.key.pem           the server's private key: the forever-certs Secret
//	certs/ca/forever_root_ca.crt    the CA certificate: the launcher's FOREVER_CA_CERT, given to players
//	certs/ca/forever_root_ca.key    the CA's private key: never shared, kept to sign the next server certificate
//
// An existing CA is kept, so a new server certificate needs no new launcher.
package certs

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

// The names the client checks.
const (
	Host   = "trinity.actual.battle.net"
	Domain = "actual.battle.net"
)

// ServerDays is the server certificate's default lifetime. macOS (and the Mac client) refuse a server certificate of
// more than 398 days, which shows as ERROR_DENIED at login.
const ServerDays = 395

// MaxServerDays is the longest server certificate Apple accepts.
const MaxServerDays = 398

const caDays = 3650

// The files, relative to the site folder.
var (
	CertFile   = filepath.Join("certs", "forever.cert.pem")
	KeyFile    = filepath.Join("certs", "forever.key.pem")
	CACertFile = filepath.Join("certs", "ca", "forever_root_ca.crt")
	CAKeyFile  = filepath.Join("certs", "ca", "forever_root_ca.key")
)

// Result says what Make did.
type Result struct {
	ServerTill time.Time
	NewCA      bool
	NewServer  bool
}

// Make writes the certificates under siteDir. It keeps an existing CA, and an existing server certificate unless
// renew is set or it ends within 30 days; days is the server certificate's lifetime.
func Make(siteDir string, days int, renew bool, now time.Time) (Result, error) {
	var res Result
	if days < 1 || days > MaxServerDays {
		return res, fmt.Errorf(
			"a server certificate of %d days: give 1 to %d (Apple refuses longer ones)",
			days,
			MaxServerDays,
		)
	}
	if err := os.MkdirAll(filepath.Join(siteDir, "certs", "ca"), 0o700); err != nil {
		return res, err
	}
	ca, caKey, err := loadCA(siteDir)
	switch {
	case errors.Is(err, errNoCA):
		if ca, caKey, err = newCA(siteDir, now); err != nil {
			return res, err
		}
		res.NewCA = true
	case err != nil:
		return res, err
	}
	if !res.NewCA && !renew {
		if till, ok := currentServer(siteDir, ca, now); ok {
			res.ServerTill = till
			return res, nil
		}
	}
	till, err := newServer(siteDir, ca, caKey, days, now)
	if err != nil {
		return res, err
	}
	res.NewServer, res.ServerTill = true, till
	return res, nil
}

func newCA(siteDir string, now time.Time) (*x509.Certificate, *rsa.PrivateKey, error) {
	key, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		return nil, nil, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:                serial(),
		Subject:                     pkix.Name{CommonName: "Forever Private Root CA"},
		NotBefore:                   now.Add(-time.Hour),
		NotAfter:                    now.AddDate(0, 0, caDays),
		IsCA:                        true,
		BasicConstraintsValid:       true,
		MaxPathLenZero:              true,
		KeyUsage:                    x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		PermittedDNSDomainsCritical: true,
		PermittedDNSDomains:         []string{Domain},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, nil, err
	}
	if err := writePEM(filepath.Join(siteDir, CAKeyFile), 0o600, pemKey(key)); err != nil {
		return nil, nil, err
	}
	if err := writePEM(filepath.Join(siteDir, CACertFile), 0o644, pemCert(der)); err != nil {
		return nil, nil, err
	}
	return cert, key, nil
}

func newServer(siteDir string, ca *x509.Certificate, caKey any, days int, now time.Time) (time.Time, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return time.Time{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: Host},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.AddDate(0, 0, days),
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:              []string{Host, "*." + Domain},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return time.Time{}, err
	}
	// the key first: a certificate without its key is worse than none
	if err := writePEM(filepath.Join(siteDir, KeyFile), 0o600, pemKey(key)); err != nil {
		return time.Time{}, err
	}
	chain := append(pemCert(der), pemCert(ca.Raw)...)
	if err := writePEM(filepath.Join(siteDir, CertFile), 0o644, chain); err != nil {
		return time.Time{}, err
	}
	return tmpl.NotAfter, nil
}

// currentServer is the existing server certificate's end, when it is signed by ca and good for 30 more days.
func currentServer(siteDir string, ca *x509.Certificate, now time.Time) (time.Time, bool) {
	if _, err := os.Stat(filepath.Join(siteDir, KeyFile)); err != nil {
		return time.Time{}, false
	}
	data, err := readSite(siteDir, CertFile)
	if err != nil {
		return time.Time{}, false
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return time.Time{}, false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil || cert.CheckSignatureFrom(ca) != nil || now.Add(30*24*time.Hour).After(cert.NotAfter) {
		return time.Time{}, false
	}
	return cert.NotAfter, true
}

// errNoCA is loadCA's answer for a site with neither of the CA's files, the only case in which Make makes one.
var errNoCA = errors.New("no CA")

// loadCA reads the site's CA; errNoCA when it has none. A CA with only one of its two files is an error, not
// a reason to make a new one: that would leave every launcher built with the old one unable to log in.
func loadCA(siteDir string) (*x509.Certificate, any, error) {
	certData, certErr := readSite(siteDir, CACertFile)
	keyData, keyErr := readSite(siteDir, CAKeyFile)
	if errors.Is(certErr, os.ErrNotExist) && errors.Is(keyErr, os.ErrNotExist) {
		return nil, nil, errNoCA
	}
	if certErr != nil {
		return nil, nil, fmt.Errorf("the CA's key is there but not its certificate: %w", certErr)
	}
	if keyErr != nil {
		return nil, nil, fmt.Errorf("the CA's certificate is there but not its key (%s): %w", CAKeyFile, keyErr)
	}
	block, _ := pem.Decode(certData)
	if block == nil {
		return nil, nil, fmt.Errorf("%s holds no PEM certificate", CACertFile)
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", CACertFile, err)
	}
	kb, _ := pem.Decode(keyData)
	if kb == nil {
		return nil, nil, fmt.Errorf("%s holds no PEM key", CAKeyFile)
	}
	key, err := parseKey(kb.Bytes)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", CAKeyFile, err)
	}
	return cert, key, nil
}

// parseKey reads a key as openssl writes one (PKCS#8, or the older PKCS#1 and SEC 1).
func parseKey(der []byte) (any, error) {
	if k, err := x509.ParsePKCS8PrivateKey(der); err == nil {
		return k, nil
	}
	if k, err := x509.ParsePKCS1PrivateKey(der); err == nil {
		return k, nil
	}
	if k, err := x509.ParseECPrivateKey(der); err == nil {
		return k, nil
	}
	return nil, errors.New("not an RSA or EC private key")
}

func pemKey(key *rsa.PrivateKey) []byte {
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		panic(err) // an RSA key always marshals
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
}

func pemCert(der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		panic(err)
	}
	return n
}

// writePEM writes through a temporary file, so a failure never leaves half a key.
func writePEM(path string, mode os.FileMode, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readSite reads a file of the site's, through an os.Root so the read stays inside the site folder.
func readSite(siteDir, name string) ([]byte, error) {
	root, err := os.OpenRoot(siteDir)
	if err != nil {
		return nil, err
	}
	data, err := root.ReadFile(name)
	return data, errors.Join(err, root.Close())
}
