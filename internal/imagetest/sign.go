package imagetest

import (
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"math/big"
	"strings"
	"testing"
	"time"
)

type signer struct {
	key     *rsa.PrivateKey
	public  []byte
	keyring []byte
	print   [20]byte
}

func number(n *big.Int) []byte {
	return append(binary.BigEndian.AppendUint16(nil, uint16(n.BitLen())), n.Bytes()...)
}

func packet(tag byte, body []byte) []byte {
	return append(binary.BigEndian.AppendUint32([]byte{0xC0 | tag, 0xFF}, uint32(len(body))), body...)
}

func newSigner(t testing.TB) *signer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s := &signer{key: key}
	s.public = binary.BigEndian.AppendUint32([]byte{4}, uint32(time.Now().Add(-time.Hour).Unix()))
	s.public = append(append(append(s.public, 1), number(key.N)...), number(big.NewInt(int64(key.E)))...)
	hashed := append(binary.BigEndian.AppendUint16([]byte{0x99}, uint16(len(s.public))), s.public...)
	s.print = sha1.Sum(hashed)
	const name = "Archive <archive@example.com>"
	hashed = append(binary.BigEndian.AppendUint32(append(hashed, 0xB4), uint32(len(name))), name...)
	s.keyring = append(append(packet(6, s.public), packet(13, []byte(name))...), s.signature(t, 0x13, hashed)...)
	return s
}

func (s *signer) signature(t testing.TB, kind byte, data []byte) []byte {
	t.Helper()
	settings := binary.BigEndian.AppendUint32([]byte{5, 2}, uint32(time.Now().Add(-time.Minute).Unix()))
	settings = append(settings, 2, 27, 3)
	head := append(binary.BigEndian.AppendUint16([]byte{4, kind, 1, 8}, uint16(len(settings))), settings...)
	whole := append(bytes.Clone(data), head...)
	whole = binary.BigEndian.AppendUint32(append(whole, 4, 0xFF), uint32(len(head)))
	sum := sha256.Sum256(whole)
	signed, err := rsa.SignPKCS1v15(nil, s.key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	body := append(head, 0, 10, 9, 16)
	body = append(append(body, s.print[12:]...), sum[0], sum[1])
	return packet(2, append(body, number(new(big.Int).SetBytes(signed))...))
}

func (s *signer) sign(t testing.TB, text string) []byte {
	t.Helper()
	text = strings.TrimSuffix(text, "\n")
	signature := s.signature(t, 1, []byte(strings.ReplaceAll(text, "\n", "\r\n")))
	return []byte("-----BEGIN PGP SIGNED MESSAGE-----\nHash: SHA256\n\n" + text +
		"\n-----BEGIN PGP SIGNATURE-----\n\n" + base64.StdEncoding.EncodeToString(signature) + "\n-----END PGP SIGNATURE-----\n")
}
