package main

// Web Push, so alerts reach phones and computers with no third-party app or
// account: the message is encrypted for the one browser that subscribed
// (RFC 8291) and signed with this hub's own key (RFC 8292, "VAPID"). The
// browser maker's push service only relays bytes it can't read.

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

var b64url = base64.RawURLEncoding

// decodeKey accepts base64url with or without padding.
func decodeKey(s string) ([]byte, error) { return b64url.DecodeString(strings.TrimRight(s, "=")) }

// encryptPush builds an aes128gcm body for one subscription. key and salt
// must be new for every message.
func encryptPush(plain, uaPublic, authSecret []byte, key *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, err
	}
	shared, err := key.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPublic := key.PublicKey().Bytes()
	info := "WebPush: info\x00" + string(uaPublic) + string(asPublic)
	ikm, err := hkdf.Key(sha256.New, shared, authSecret, info, 32)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Key(sha256.New, ikm, salt, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	out := append([]byte{}, salt...)
	out = binary.BigEndian.AppendUint32(out, 4096)
	out = append(out, byte(len(asPublic)))
	out = append(out, asPublic...)
	// 0x02 marks the last (only) record.
	return gcm.Seal(out, nonce, append(append([]byte{}, plain...), 2), nil), nil
}

// vapidKey returns the hub's signing key, making one the first time.
func (app *App) vapidKey() (*ecdsa.PrivateKey, []byte, error) {
	app.vapidMu.Lock()
	defer app.vapidMu.Unlock()
	if raw, err := decodeKey(app.store.Setting("push_private_key")); err == nil && len(raw) == 32 {
		key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), raw)
		if err != nil {
			return nil, nil, err
		}
		pub, err := key.PublicKey.Bytes()
		return key, pub, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	raw, err := key.Bytes()
	if err != nil {
		return nil, nil, err
	}
	if err := app.setSetting("push_private_key", b64url.EncodeToString(raw)); err != nil {
		return nil, nil, err
	}
	pub, err := key.PublicKey.Bytes()
	return key, pub, err
}

// vapidHeader proves to the push service which hub is sending.
func (app *App) vapidHeader(endpoint string) (string, error) {
	key, pub, err := app.vapidKey()
	if err != nil {
		return "", err
	}
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	// Push services want a way to reach the sender; no one's address is needed.
	subject := app.emailBaseURL()
	if !strings.HasPrefix(subject, "https://") {
		subject = "https://github.com/AC3Labs/LANHub"
	}
	claims, _ := json.Marshal(map[string]any{"aud": u.Scheme + "://" + u.Host, "exp": time.Now().Add(12 * time.Hour).Unix(), "sub": subject})
	unsigned := b64url.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64url.EncodeToString(claims)
	sum := sha256.Sum256([]byte(unsigned))
	r, s, err := ecdsa.Sign(rand.Reader, key, sum[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + unsigned + "." + b64url.EncodeToString(sig) + ", k=" + b64url.EncodeToString(pub), nil
}

// newPushClient only talks to public addresses: a subscription's address
// comes from the browser, so it must not be able to aim the hub at the LAN.
func newPushClient() *http.Client {
	dialer := &net.Dialer{Timeout: 5 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}
		if ip := net.ParseIP(host); ip == nil || !ip.IsGlobalUnicast() || ip.IsPrivate() {
			return fmt.Errorf("%s isn't a public push service", host)
		}
		return nil
	}}
	return &http.Client{
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{DialContext: dialer.DialContext, ForceAttemptHTTP2: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

var errSubscriptionGone = errors.New("the browser cancelled this subscription")

// sendPush delivers one already-encoded payload to one browser.
func (app *App) sendPush(ctx context.Context, sub pushSub, payload []byte, urgency string) error {
	uaPublic, err1 := decodeKey(sub.P256dh)
	auth, err2 := decodeKey(sub.Auth)
	if err1 != nil || err2 != nil {
		return errSubscriptionGone
	}
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	body, err := encryptPush(payload, uaPublic, auth, key, salt)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	header, err := app.vapidHeader(sub.Endpoint)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", header)
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("TTL", "86400")
	req.Header.Set("Urgency", urgency)
	resp, err := app.push.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone:
		return errSubscriptionGone
	case resp.StatusCode >= 300:
		why, _ := io.ReadAll(io.LimitReader(resp.Body, 200))
		return fmt.Errorf("the push service answered %d %s", resp.StatusCode, strings.TrimSpace(string(why)))
	}
	return nil
}
