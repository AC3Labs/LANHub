package main

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
)

// Agents on the LAN serve self-signed certificates, so the hub can't check
// them against a certificate authority. Instead it remembers each agent's
// certificate the first time it connects (trust on first use, like SSH) and
// refuses a different one afterwards, so a device on the network can't pose
// as an agent and collect its token. Re-entering the agent's token on the
// machine's settings (or changing its address) forgets the old certificate.

const certPinTable = `CREATE TABLE IF NOT EXISTS go_machine_certs (
	machine_id INTEGER PRIMARY KEY,
	sha256 TEXT NOT NULL,
	first_seen TEXT NOT NULL
)`

// ErrCertChanged is returned (wrapped in the TLS error) when an agent shows
// a different certificate from the one the hub remembered.
var ErrCertChanged = errors.New("this agent's certificate changed since the hub first connected, so the hub didn't send it the token. " +
	"If you reinstalled the agent or replaced its certificate, open the machine's settings and enter its agent token again to accept the new certificate")

func certFingerprint(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// checkCertPin remembers the first certificate seen for a machine and
// accepts only that one afterwards.
func (s *Store) checkCertPin(machineID int64, cert *x509.Certificate) error {
	fp := certFingerprint(cert.Raw)
	var have string
	err := s.db.QueryRow(`SELECT sha256 FROM go_machine_certs WHERE machine_id = ?`, machineID).Scan(&have)
	if errors.Is(err, sql.ErrNoRows) {
		_, err = s.db.Exec(`INSERT OR IGNORE INTO go_machine_certs (machine_id, sha256, first_seen) VALUES (?, ?, ?)`, machineID, fp, nowDB())
		if err != nil {
			return err
		}
		// Another connection may have pinned first: compare with what's stored.
		err = s.db.QueryRow(`SELECT sha256 FROM go_machine_certs WHERE machine_id = ?`, machineID).Scan(&have)
	}
	if err != nil {
		return err
	}
	if have != fp {
		return ErrCertChanged
	}
	return nil
}

// ForgetCertPin drops a machine's remembered certificate; the next connection pins again.
func (s *Store) ForgetCertPin(machineID int64) {
	s.db.Exec(`DELETE FROM go_machine_certs WHERE machine_id = ?`, machineID)
	pinnedClients.Delete(machineID)
}

// pinnedClients holds one HTTP client per machine (keeps its connections
// pooled); each new TLS connection checks the certificate against the pin.
var pinnedClients sync.Map // machine ID -> *http.Client

func (s *Store) pinnedClient(machineID int64) *http.Client {
	if c, ok := pinnedClients.Load(machineID); ok {
		return c.(*http.Client)
	}
	t := newAgentTransport(true)
	t.TLSClientConfig = &tls.Config{
		InsecureSkipVerify: true, // no CA for a self-signed LAN cert: VerifyConnection checks the pin instead
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return errors.New("the agent sent no certificate")
			}
			return s.checkCertPin(machineID, cs.PeerCertificates[0])
		},
	}
	c, _ := pinnedClients.LoadOrStore(machineID, &http.Client{Transport: t})
	return c.(*http.Client)
}
