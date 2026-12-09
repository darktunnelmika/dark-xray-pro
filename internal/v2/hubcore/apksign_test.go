package hubcore

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func testZip(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{"AndroidManifest.xml": "manifest", "classes.dex": strings.Repeat("dex", 400000)} {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// readLP reads one uint32 length-prefixed field.
func readLP(t *testing.T, b []byte) ([]byte, []byte) {
	t.Helper()
	if len(b) < 4 {
		t.Fatal("short field")
	}
	n := int(binary.LittleEndian.Uint32(b))
	if len(b) < 4+n {
		t.Fatalf("field of %d in %d bytes", n, len(b)-4)
	}
	return b[4 : 4+n], b[4+n:]
}

func TestSignAPKv2(t *testing.T) {
	apk := testZip(t)
	key, cert, err := newSigningKey("test")
	if err != nil {
		t.Fatal(err)
	}
	out, err := signAPKv2(apk, key, cert)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zip.NewReader(bytes.NewReader(out), int64(len(out))); err != nil {
		t.Fatalf("signed APK is not a zip any more: %v", err)
	}
	if _, _, _, err := apkSections(out); err == nil || !strings.Contains(err.Error(), "already signed") {
		t.Fatalf("signing twice: %v", err)
	}
	// Read the block back the way Android does and check the signature and
	// the digest.
	eocd := len(out) - 22
	cdOff := int(binary.LittleEndian.Uint32(out[eocd+16:]))
	if string(out[cdOff-16:cdOff]) != apkSigBlockMagic {
		t.Fatal("no signing block before the central directory")
	}
	size := int(binary.LittleEndian.Uint64(out[cdOff-24:]))
	blockStart := cdOff - size - 8
	if int(binary.LittleEndian.Uint64(out[blockStart:])) != size {
		t.Fatal("block sizes differ")
	}
	pair := out[blockStart+8 : cdOff-24]
	if binary.LittleEndian.Uint32(pair[8:]) != apkV2BlockID {
		t.Fatal("not a v2 block")
	}
	signers, _ := readLP(t, pair[12:])
	signer, _ := readLP(t, signers)
	signedData, rest := readLP(t, signer)
	sigs, rest := readLP(t, rest)
	pubDER, _ := readLP(t, rest)
	sig1, _ := readLP(t, sigs)
	if binary.LittleEndian.Uint32(sig1) != apkSigRSASHA256 {
		t.Fatal("algorithm")
	}
	sig, _ := readLP(t, sig1[4:])
	pub, err := x509.ParsePKIXPublicKey(pubDER)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(signedData)
	if err := rsa.VerifyPKCS1v15(pub.(*rsa.PublicKey), crypto.SHA256, sum[:], sig); err != nil {
		t.Fatalf("signature: %v", err)
	}
	digests, _ := readLP(t, signedData)
	d1, _ := readLP(t, digests)
	digest, _ := readLP(t, d1[4:])
	// v2 digests the end record with the central directory offset pointing
	// at the signing block.
	end := append([]byte(nil), out[eocd:]...)
	binary.LittleEndian.PutUint32(end[16:], uint32(blockStart))
	if want := apkDigest(out[:blockStart], out[cdOff:eocd], end); !bytes.Equal(digest, want) {
		t.Fatal("digest does not match the content")
	}
}

// With an Android build tools' apksigner and a real app (CI), the signed
// app must pass Android's own check.
func TestSignAPKv2Apksigner(t *testing.T) {
	tool, app := os.Getenv("DARKPAY_APKSIGNER"), os.Getenv("DARKPAY_APK")
	if tool == "" || app == "" {
		t.Skip("set DARKPAY_APKSIGNER and DARKPAY_APK to check a real app")
	}
	raw, err := os.ReadFile(app)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := newStore(t)
	key, cert, err := s.darkpaySigner(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out, err := signAPKv2(raw, key, cert)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "signed.apk")
	if err := os.WriteFile(path, out, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := exec.Command(tool, "verify", "--verbose", "--min-sdk-version", "24", path).CombinedOutput()
	if err != nil || !strings.Contains(string(res), "Verified using v2 scheme (APK Signature Scheme v2): true") {
		t.Fatalf("apksigner: %v\n%s", err, res)
	}
	// The same hub signs again with the same key (updates install over).
	key2, _, _ := s.darkpaySigner(context.Background())
	if key2.N.Cmp(key.N) != 0 {
		t.Fatal("the hub's key changed")
	}
}
