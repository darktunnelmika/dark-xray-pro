package hubcore

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"math/big"
	"sync"
	"time"
)

// The DarkPay app ships unsigned inside the hub; each hub signs it with a
// key of its own the first time the app is downloaded and keeps that key,
// so the app's later versions install over the first one. No signing key
// is ever published with the code.
//
// Signing is APK Signature Scheme v2 (Android 7.0+, the app's minimum):
// an APK Signing Block holding the SHA-256 digests of the APK's sections,
// signed with RSA, is put between the ZIP entries and the central
// directory. The APK must already be zip-aligned (the build does that).

const (
	apkSigBlockMagic = "APK Sig Block 42"
	apkV2BlockID     = 0x7109871a
	apkSigRSASHA256  = 0x0103 // RSASSA-PKCS1-v1_5 with SHA2-256
	apkChunk         = 1 << 20
)

var errNotAPK = errors.New("not a zip file")

// apkSections finds the central directory and the end-of-central-directory
// record of a ZIP.
func apkSections(apk []byte) (cdOff, cdSize, eocdOff int, err error) {
	const eocdMin = 22
	if len(apk) < eocdMin {
		return 0, 0, 0, errNotAPK
	}
	start := len(apk) - eocdMin - 0xffff
	if start < 0 {
		start = 0
	}
	eocdOff = -1
	for i := len(apk) - eocdMin; i >= start; i-- {
		if binary.LittleEndian.Uint32(apk[i:]) == 0x06054b50 && i+eocdMin+int(binary.LittleEndian.Uint16(apk[i+20:])) == len(apk) {
			eocdOff = i
			break
		}
	}
	if eocdOff < 0 {
		return 0, 0, 0, errNotAPK
	}
	cdSize = int(binary.LittleEndian.Uint32(apk[eocdOff+12:]))
	cdOff = int(binary.LittleEndian.Uint32(apk[eocdOff+16:]))
	if cdOff+cdSize != eocdOff {
		return 0, 0, 0, errors.New("zip: unexpected data before the end record (already signed, or ZIP64)")
	}
	if cdOff >= 16+8 && string(apk[cdOff-16:cdOff]) == apkSigBlockMagic {
		return 0, 0, 0, errors.New("the APK is already signed")
	}
	return cdOff, cdSize, eocdOff, nil
}

// apkDigest is v2's chunked SHA-256 over the sections, in order.
func apkDigest(sections ...[]byte) []byte {
	var sums [][]byte
	for _, sec := range sections {
		for off := 0; off < len(sec); off += apkChunk {
			end := min(off+apkChunk, len(sec))
			h := sha256.New()
			var hdr [5]byte
			hdr[0] = 0xa5
			binary.LittleEndian.PutUint32(hdr[1:], uint32(end-off))
			h.Write(hdr[:])
			h.Write(sec[off:end])
			sums = append(sums, h.Sum(nil))
		}
	}
	h := sha256.New()
	var hdr [5]byte
	hdr[0] = 0x5a
	binary.LittleEndian.PutUint32(hdr[1:], uint32(len(sums)))
	h.Write(hdr[:])
	for _, s := range sums {
		h.Write(s)
	}
	return h.Sum(nil)
}

// lp is a uint32 length-prefixed field.
func lp(parts ...[]byte) []byte {
	var n int
	for _, p := range parts {
		n += len(p)
	}
	out := make([]byte, 4, 4+n)
	binary.LittleEndian.PutUint32(out, uint32(n))
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func u32(v uint32) []byte {
	b := make([]byte, 4)
	binary.LittleEndian.PutUint32(b, v)
	return b
}

func u64(v uint64) []byte {
	b := make([]byte, 8)
	binary.LittleEndian.PutUint64(b, v)
	return b
}

// signAPKv2 returns apk signed with key and its certificate.
func signAPKv2(apk []byte, key *rsa.PrivateKey, certDER []byte) ([]byte, error) {
	cdOff, cdSize, eocdOff, err := apkSections(apk)
	if err != nil {
		return nil, err
	}
	// The signing block will start where the central directory starts now,
	// which is what v2 says the end record's offset field reads as.
	digest := apkDigest(apk[:cdOff], apk[cdOff:cdOff+cdSize], apk[eocdOff:])
	signedData := append(append(
		lp(lp(u32(apkSigRSASHA256), lp(digest))), // digests
		lp(lp(certDER))...),                      // certificates
		lp()...) // additional attributes: none
	sum := sha256.Sum256(signedData)
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
	if err != nil {
		return nil, err
	}
	pub, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil, err
	}
	signer := lp(lp(signedData), lp(lp(u32(apkSigRSASHA256), lp(sig))), lp(pub))
	value := lp(signer) // the sequence of signers: one
	pair := append(u64(uint64(4+len(value))), append(u32(apkV2BlockID), value...)...)
	size := uint64(len(pair) + 8 + 16)
	var block bytes.Buffer
	block.Write(u64(size))
	block.Write(pair)
	block.Write(u64(size))
	block.WriteString(apkSigBlockMagic)

	out := make([]byte, 0, len(apk)+block.Len())
	out = append(out, apk[:cdOff]...)
	out = append(out, block.Bytes()...)
	out = append(out, apk[cdOff:]...)
	binary.LittleEndian.PutUint32(out[eocdOff+block.Len()+16:], uint32(cdOff+block.Len()))
	return out, nil
}

// newSigningKey makes an RSA key and a self-signed certificate for it.
func newSigningKey(cn string) (*rsa.PrivateKey, []byte, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, nil, err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	now := time.Now()
	tpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: cn, Organization: []string{"Dark Xray Pro"}},
		NotBefore: now.Add(-24 * time.Hour), NotAfter: now.AddDate(40, 0, 0)}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	return key, der, err
}

// darkpaySigner is this hub's key for the app, made on first use.
func (s *Store) darkpaySigner(ctx context.Context) (*rsa.PrivateKey, []byte, error) {
	if raw := s.Setting(ctx, "darkpay_signing"); raw != "" {
		var key *rsa.PrivateKey
		var cert []byte
		rest := []byte(raw)
		for {
			var b *pem.Block
			b, rest = pem.Decode(rest)
			if b == nil {
				break
			}
			switch b.Type {
			case "RSA PRIVATE KEY":
				key, _ = x509.ParsePKCS1PrivateKey(b.Bytes)
			case "CERTIFICATE":
				cert = b.Bytes
			}
		}
		if key != nil && cert != nil {
			return key, cert, nil
		}
	}
	key, cert, err := newSigningKey("DarkPay")
	if err != nil {
		return nil, nil, err
	}
	raw := append(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})...)
	if err := s.SetSetting(ctx, "darkpay_signing", string(raw)); err != nil {
		return nil, nil, err
	}
	return key, cert, nil
}

var darkpayAPK struct {
	sync.Mutex
	data []byte
}

// DarkPayAPK is the app signed with this hub's key (made once per run).
func (s *Store) DarkPayAPK(ctx context.Context) ([]byte, error) {
	darkpayAPK.Lock()
	defer darkpayAPK.Unlock()
	if darkpayAPK.data != nil {
		return darkpayAPK.data, nil
	}
	raw, err := darkpayAppFS.ReadFile("darkpayapp/darkpay-unsigned.apk")
	if err != nil {
		return nil, ErrNotFound
	}
	key, cert, err := s.darkpaySigner(ctx)
	if err != nil {
		return nil, err
	}
	out, err := signAPKv2(raw, key, cert)
	if err != nil {
		return nil, err
	}
	darkpayAPK.data = out
	return out, nil
}
