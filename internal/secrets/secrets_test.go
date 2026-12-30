package secrets

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testKey() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i*7 + 3)
	}
	return k
}

// urlKey contains bytes that encode differently in std vs url base64.
func urlKey() []byte {
	return bytes.Repeat([]byte{0xfb}, 32)
}

func TestNew(t *testing.T) {
	s, err := New(testKey())
	if err != nil {
		t.Fatalf("New(32 bytes): %v", err)
	}
	if s == nil {
		t.Fatal("New returned nil sealer")
	}
	for _, n := range []int{0, 1, 16, 31, 33, 64} {
		if _, err := New(make([]byte, n)); err == nil {
			t.Errorf("New(%d bytes) = nil error, want error", n)
		}
	}
	if _, err := New(nil); err == nil {
		t.Error("New(nil) = nil error, want error")
	}
}

func TestParseKeyHex(t *testing.T) {
	key := testKey()
	for _, in := range []string{
		hex.EncodeToString(key),
		strings.ToUpper(hex.EncodeToString(key)),
		"  " + hex.EncodeToString(key) + "\n",
	} {
		got, err := ParseKey(in)
		if err != nil {
			t.Errorf("ParseKey(%q): %v", in, err)
			continue
		}
		if !bytes.Equal(got, key) {
			t.Errorf("ParseKey(%q) = %x, want %x", in, got, key)
		}
	}
}

func TestParseKeyBase64Variants(t *testing.T) {
	key := urlKey()
	std := base64.StdEncoding.EncodeToString(key)
	rawStd := base64.RawStdEncoding.EncodeToString(key)
	url := base64.URLEncoding.EncodeToString(key)
	rawURL := base64.RawURLEncoding.EncodeToString(key)

	// Sanity: the std and url encodings really do differ for this key.
	if std == url {
		t.Fatalf("test setup: std and url encodings are identical (%q)", std)
	}
	if !strings.ContainsAny(url, "-_") {
		t.Fatalf("test setup: url encoding %q has no url-only chars", url)
	}

	for name, in := range map[string]string{
		"std":     std,
		"rawStd":  rawStd,
		"url":     url,
		"rawURL":  rawURL,
		"padded":  " " + std + "\n",
		"rawURLs": "\t" + rawURL + " ",
	} {
		got, err := ParseKey(in)
		if err != nil {
			t.Errorf("ParseKey %s (%q): %v", name, in, err)
			continue
		}
		if !bytes.Equal(got, key) {
			t.Errorf("ParseKey %s = %x, want %x", name, got, key)
		}
	}
}

func TestParseKeyErrors(t *testing.T) {
	if _, err := ParseKey(""); !errors.Is(err, ErrNoKey) {
		t.Errorf("ParseKey(\"\") err = %v, want ErrNoKey", err)
	}
	if _, err := ParseKey("   \n"); !errors.Is(err, ErrNoKey) {
		t.Errorf("ParseKey(whitespace) err = %v, want ErrNoKey", err)
	}

	bad := []string{
		"short",
		hex.EncodeToString(make([]byte, 16)),
		hex.EncodeToString(make([]byte, 31)),
		hex.EncodeToString(make([]byte, 33)),
		base64.StdEncoding.EncodeToString(make([]byte, 16)),
		base64.StdEncoding.EncodeToString(make([]byte, 31)),
		base64.StdEncoding.EncodeToString(make([]byte, 33)),
		base64.RawURLEncoding.EncodeToString(make([]byte, 31)),
		strings.Repeat("z", 64),
		"not-a-key!",
	}
	for _, in := range bad {
		if got, err := ParseKey(in); err == nil {
			t.Errorf("ParseKey(%q) = %x, want error", in, got)
		}
	}
}

func TestGenerateKey(t *testing.T) {
	k1, err := GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	if len(k1) != 32 {
		t.Fatalf("GenerateKey len = %d, want 32", len(k1))
	}
	k2, err := GenerateKey()
	if err != nil {
		t.Fatalf("GenerateKey second: %v", err)
	}
	if bytes.Equal(k1, k2) {
		t.Error("GenerateKey returned the same key twice")
	}
	s, err := New(k1)
	if err != nil {
		t.Fatalf("New(generated key): %v", err)
	}
	ct, err := s.Seal("org_1", []byte("hello"))
	if err != nil {
		t.Fatalf("Seal with generated key: %v", err)
	}
	pt, err := s.Open("org_1", ct)
	if err != nil {
		t.Fatalf("Open with generated key: %v", err)
	}
	if string(pt) != "hello" {
		t.Errorf("Open = %q, want hello", pt)
	}
}

func TestSealOpenRoundTrip(t *testing.T) {
	s, err := New(testKey())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	for _, pt := range [][]byte{
		[]byte("sk-test-\x00\x01\xfe\xff"),
		{},
		[]byte("a longer secret spanning more than one AES block of plaintext data"),
	} {
		ct, err := s.Seal("org_abc", pt)
		if err != nil {
			t.Fatalf("Seal(%q): %v", pt, err)
		}
		if !bytes.HasPrefix(ct, []byte("v1:")) {
			t.Errorf("Seal(%q) ciphertext lacks v1: prefix: %x", pt, ct)
		}
		if len(pt) > 0 && bytes.Contains(ct, pt) {
			t.Errorf("Seal(%q) ciphertext contains plaintext", pt)
		}
		got, err := s.Open("org_abc", ct)
		if err != nil {
			t.Fatalf("Open(%q): %v", pt, err)
		}
		if !bytes.Equal(got, pt) {
			t.Errorf("Open = %q, want %q", got, pt)
		}
	}
}

func TestSealRandomNonce(t *testing.T) {
	s, err := New(testKey())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	pt := []byte("same plaintext")
	ct1, err := s.Seal("org_1", pt)
	if err != nil {
		t.Fatalf("Seal first: %v", err)
	}
	ct2, err := s.Seal("org_1", pt)
	if err != nil {
		t.Fatalf("Seal second: %v", err)
	}
	if bytes.Equal(ct1, ct2) {
		t.Error("two Seal calls of the same plaintext produced identical ciphertext")
	}
	for _, ct := range [][]byte{ct1, ct2} {
		got, err := s.Open("org_1", ct)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		if !bytes.Equal(got, pt) {
			t.Errorf("Open = %q, want %q", got, pt)
		}
	}
}

func TestOpenWrongOrg(t *testing.T) {
	s, err := New(testKey())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ct, err := s.Seal("org_1", []byte("bound to org_1"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if _, err := s.Open("org_2", ct); !errors.Is(err, ErrBadCipher) {
		t.Errorf("Open wrong org err = %v, want ErrBadCipher", err)
	}
	if _, err := s.Open("", ct); !errors.Is(err, ErrBadCipher) {
		t.Errorf("Open empty org err = %v, want ErrBadCipher", err)
	}
}

func TestOpenTamperedCiphertext(t *testing.T) {
	s, err := New(testKey())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	ct, err := s.Seal("org_1", []byte("do not tamper"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}

	flipLast := append([]byte(nil), ct...)
	flipLast[len(flipLast)-1] ^= 0x01
	if _, err := s.Open("org_1", flipLast); !errors.Is(err, ErrBadCipher) {
		t.Errorf("Open flipped ciphertext byte err = %v, want ErrBadCipher", err)
	}

	flipNonce := append([]byte(nil), ct...)
	flipNonce[len("v1:")+1] ^= 0x80
	if _, err := s.Open("org_1", flipNonce); !errors.Is(err, ErrBadCipher) {
		t.Errorf("Open flipped nonce byte err = %v, want ErrBadCipher", err)
	}

	badPrefix := append([]byte("v2:"), ct[len("v1:"):]...)
	if _, err := s.Open("org_1", badPrefix); !errors.Is(err, ErrBadCipher) {
		t.Errorf("Open bad prefix err = %v, want ErrBadCipher", err)
	}

	for _, in := range [][]byte{
		nil,
		{},
		[]byte("v1:"),
		ct[:len("v1:")+5],
		ct[:len(ct)-1],
		append(append([]byte(nil), ct...), 0x00),
	} {
		if _, err := s.Open("org_1", in); !errors.Is(err, ErrBadCipher) {
			t.Errorf("Open(%x) err = %v, want ErrBadCipher", in, err)
		}
	}
}

func TestOpenWrongKey(t *testing.T) {
	s1, err := New(testKey())
	if err != nil {
		t.Fatalf("New s1: %v", err)
	}
	other := testKey()
	other[0] ^= 0xff
	s2, err := New(other)
	if err != nil {
		t.Fatalf("New s2: %v", err)
	}
	ct, err := s1.Seal("org_1", []byte("secret"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if _, err := s2.Open("org_1", ct); !errors.Is(err, ErrBadCipher) {
		t.Errorf("Open with wrong key err = %v, want ErrBadCipher", err)
	}
}

func TestFromEnv(t *testing.T) {
	key := testKey()

	t.Setenv("ARAN_MASTER_KEY", hex.EncodeToString(key))
	s, err := FromEnv()
	if err != nil {
		t.Fatalf("FromEnv hex: %v", err)
	}
	ct, err := s.Seal("org_1", []byte("from env"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	pt, err := s.Open("org_1", ct)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if string(pt) != "from env" {
		t.Errorf("Open = %q, want from env", pt)
	}

	t.Setenv("ARAN_MASTER_KEY", base64.StdEncoding.EncodeToString(key))
	if _, err := FromEnv(); err != nil {
		t.Errorf("FromEnv base64: %v", err)
	}

	t.Setenv("ARAN_MASTER_KEY", "")
	if _, err := FromEnv(); !errors.Is(err, ErrNoKey) {
		t.Errorf("FromEnv empty err = %v, want ErrNoKey", err)
	}

	t.Setenv("ARAN_MASTER_KEY", "too-short")
	if _, err := FromEnv(); err == nil {
		t.Error("FromEnv bad key = nil error, want error")
	}
}

func TestFromFile(t *testing.T) {
	key := testKey()
	dir := t.TempDir()

	hexPath := filepath.Join(dir, "key.hex")
	if err := os.WriteFile(hexPath, []byte(hex.EncodeToString(key)+"\n"), 0o600); err != nil {
		t.Fatalf("write hex key: %v", err)
	}
	s, err := FromFile(hexPath)
	if err != nil {
		t.Fatalf("FromFile hex: %v", err)
	}
	ct, err := s.Seal("org_1", []byte("from file"))
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	pt, err := s.Open("org_1", ct)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if string(pt) != "from file" {
		t.Errorf("Open = %q, want from file", pt)
	}

	b64Path := filepath.Join(dir, "key.b64")
	if err := os.WriteFile(b64Path, []byte(base64.RawURLEncoding.EncodeToString(urlKey())+"\n"), 0o600); err != nil {
		t.Fatalf("write base64 key: %v", err)
	}
	if _, err := FromFile(b64Path); err != nil {
		t.Errorf("FromFile base64: %v", err)
	}

	if _, err := FromFile(filepath.Join(dir, "missing.key")); err == nil {
		t.Error("FromFile missing = nil error, want error")
	}

	badPath := filepath.Join(dir, "bad.key")
	if err := os.WriteFile(badPath, []byte("not a key"), 0o600); err != nil {
		t.Fatalf("write bad key: %v", err)
	}
	if _, err := FromFile(badPath); err == nil {
		t.Error("FromFile bad key = nil error, want error")
	}

	emptyPath := filepath.Join(dir, "empty.key")
	if err := os.WriteFile(emptyPath, []byte(""), 0o600); err != nil {
		t.Fatalf("write empty key: %v", err)
	}
	if _, err := FromFile(emptyPath); !errors.Is(err, ErrNoKey) {
		t.Errorf("FromFile empty err = %v, want ErrNoKey", err)
	}
}
