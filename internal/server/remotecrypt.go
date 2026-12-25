package server

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// What the phone gets to see in full goes through the server of the dashboard,
// which must neither be able to read it nor to make something up. So phone and
// computer agree on keys, with a secret that the phone reads off the screen of
// the computer. The app does the same in RemoteCrypto.java, and both have to
// agree with testdata/remote.json.
//
//	computer  offer   its public key
//	phone     join    a hash of its own public key and a random number
//	computer  nonce   a random number
//	phone     reveal  what was hashed
//
// The phone has a second key, for signatures. The system of the phone only lets
// the app use it for some minutes after the user has shown a finger or typed the
// code of the screen lock, so it proves that somebody did.
//
// All of it is signed with the secret. Both then show six digits made from
// everything above, which the user compares. Because the phone is bound to its
// key before it knows the number of the computer, and the other way round, even
// somebody who has got hold of the secret has one try in a million, and cannot
// look for a key that gives the same digits.

const remoteLabel = "tengen-remote/1"

var (
	b64       = base64.RawURLEncoding
	errForged = errors.New("this does not come from the other side")
)

func random(n int) []byte {
	b := make([]byte, n)
	rand.Read(b) // never fails
	return b
}

// joined is what gets signed or hashed. None of the parts can have a | in it.
func joined(parts ...string) []byte {
	return []byte(remoteLabel + "|" + strings.Join(parts, "|"))
}

func macOf(secret []byte, parts ...string) string {
	m := hmac.New(sha256.New, secret)
	m.Write(joined(parts...))
	return b64.EncodeToString(m.Sum(nil))
}

func signed(secret []byte, mac string, parts ...string) bool {
	return hmac.Equal([]byte(mac), []byte(macOf(secret, parts...)))
}

func hashed(parts ...string) []byte {
	sum := sha256.Sum256(joined(parts...))
	return sum[:]
}

// note is what goes over the wire. Keys and numbers are base64url.
type note struct {
	Kind   string `json:"k"`
	Pub    string `json:"pub,omitempty"`
	Commit string `json:"commit,omitempty"`
	Nonce  string `json:"nonce,omitempty"`
	Name   string `json:"name,omitempty"` // of the phone, base64url as well
	Sign   string `json:"sign,omitempty"` // the key it signs answers with, empty if it has no screen lock
	Mac    string `json:"mac,omitempty"`
	Seq    uint64 `json:"seq,omitempty"`
	Data   string `json:"data,omitempty"`
}

// keys are what both sides have in the end, one for each direction.
type keys struct {
	Out []byte `json:"out"` // from here to the phone
	In  []byte `json:"in"`
}

// handshake is the side of the computer.
type handshake struct {
	id                 string
	secret             []byte
	key                *ecdh.PrivateKey
	commit, nonce, pub string
	name, sign         string // of the phone
	code               string // for the user to compare
	keys               keys
}

func newHandshake() (*handshake, error) {
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	return &handshake{id: b64.EncodeToString(random(16)), secret: random(32), key: key, nonce: b64.EncodeToString(random(16))}, err
}

func (x *handshake) ownPub() string { return b64.EncodeToString(x.key.PublicKey().Bytes()) }

func (x *handshake) offer() note {
	pub := x.ownPub()
	return note{Kind: "offer", Pub: pub, Mac: macOf(x.secret, "offer", x.id, pub)}
}

// joins takes the first message of the phone and answers it. Only one phone can
// join.
func (x *handshake) joins(n note) (note, error) {
	if x.commit != "" && x.commit != n.Commit || !signed(x.secret, n.Mac, "join", x.id, x.ownPub(), n.Commit) {
		return note{}, errForged
	}
	x.commit = n.Commit
	return note{Kind: "nonce", Nonce: x.nonce, Mac: macOf(x.secret, "nonce", x.id, x.commit, x.nonce)}, nil
}

// reveals takes the second one. After that both know the keys.
func (x *handshake) reveals(n note) error {
	if x.commit == "" || x.pub != "" || !signed(x.secret, n.Mac, "reveal", x.id, n.Pub, n.Nonce, n.Name, n.Sign) ||
		b64.EncodeToString(hashed("commit", x.id, n.Pub, n.Nonce, n.Sign)) != x.commit {
		return errForged
	}
	raw, err := b64.DecodeString(n.Pub)
	if err != nil {
		return err
	}
	pub, err := ecdh.P256().NewPublicKey(raw) // checks that it is on the curve
	if err != nil {
		return err
	}
	if n.Sign != "" {
		if _, err := signKey(n.Sign); err != nil {
			return err
		}
	}
	name, err := b64.DecodeString(n.Name)
	if err != nil {
		return err
	}
	shared, err := x.key.ECDH(pub)
	if err != nil {
		return err
	}
	all := hashed("all", x.id, x.ownPub(), n.Pub, x.nonce, n.Nonce, n.Sign)
	if x.keys, err = agreed(shared, x.secret, all); err != nil {
		return err
	}
	x.pub, x.sign, x.name, x.code = n.Pub, n.Sign, shorten(strings.Join(strings.Fields(string(name)), " "), 40), digits(all)
	return nil
}

func signKey(s string) (*ecdsa.PublicKey, error) {
	raw, err := b64.DecodeString(s)
	if err != nil {
		return nil, err
	}
	return ecdsa.ParseUncompressedPublicKey(elliptic.P256(), raw)
}

// unlocked tells whether the user has unlocked the key for this.
func unlocked(key, pair, body, sig string) bool {
	k, err := signKey(key)
	raw, err2 := b64.DecodeString(sig)
	return err == nil && err2 == nil && ecdsa.VerifyASN1(k, hashed("act", pair, body), raw)
}

func digits(all []byte) string {
	return fmt.Sprintf("%06d", binary.BigEndian.Uint64(hashed("code", b64.EncodeToString(all))[:8])%1_000_000)
}

func agreed(shared, secret, all []byte) (k keys, err error) {
	from := append(append([]byte{}, shared...), secret...)
	if k.Out, err = hkdf.Key(sha256.New, from, all, remoteLabel+" pc>phone", 32); err != nil {
		return
	}
	k.In, err = hkdf.Key(sha256.New, from, all, remoteLabel+" phone>pc", 32)
	return
}

const (
	toPhone = "pc>phone"
	toPC    = "phone>pc"
)

func sealer(key []byte) (cipher.AEAD, error) {
	c, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(c)
}

// seal encrypts v. The nonce is random every time: a counter could begin anew
// when Tengen does. What it is bound to besides cannot be changed on the way.
func seal(key []byte, pair, direction string, seq uint64, v any) (note, error) {
	raw, err := encode(v)
	if err != nil {
		return note{}, err
	}
	return sealWith(key, random(12), pair, direction, seq, raw)
}

func sealWith(key, nonce []byte, pair, direction string, seq uint64, raw []byte) (note, error) {
	c, err := sealer(key)
	if err != nil {
		return note{}, err
	}
	return note{Kind: "sealed", Seq: seq, Nonce: b64.EncodeToString(nonce),
		Data: b64.EncodeToString(c.Seal(nil, nonce, raw, joined(pair, direction, fmt.Sprint(seq))))}, nil
}

func open(key []byte, pair, direction string, n note, v any) error {
	c, err := sealer(key)
	if err != nil {
		return err
	}
	nonce, err1 := b64.DecodeString(n.Nonce)
	data, err2 := b64.DecodeString(n.Data)
	if n.Kind != "sealed" || err1 != nil || err2 != nil || len(nonce) != c.NonceSize() {
		return errForged
	}
	raw, err := c.Open(nil, nonce, data, joined(pair, direction, fmt.Sprint(n.Seq)))
	if err != nil {
		return errForged
	}
	return json.Unmarshal(raw, v)
}
