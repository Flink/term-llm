package secretbox

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/term-llm/term-llm/internal/fileprivacy"
)

const (
	KeyFileName = "secret-custody.key"

	FormatText = "text"
	FormatJSON = "json"
	FormatPEM  = "pem"

	keyHeader     = "tlp-secret-key-v1:"
	keyRawBytes   = 32
	keyFileLen    = len(keyHeader) + keyRawBytes*2 + 1
	cipherVersion = byte(1)
)

// NormalizeFormat validates a secret format, mapping empty to FormatText.
func NormalizeFormat(raw string) (string, error) {
	switch raw {
	case "", FormatText:
		return FormatText, nil
	case FormatJSON, FormatPEM:
		return raw, nil
	default:
		return "", errors.New("secret format must be text, json, or pem")
	}
}

// IsStructured reports whether format is a signing-only structured format.
func IsStructured(format string) bool {
	return format == FormatJSON || format == FormatPEM
}

// KeyPath returns the dedicated secret custody key path inside stateDir.
func KeyPath(stateDir string) string {
	if stateDir == "" {
		return ""
	}
	return filepath.Join(stateDir, KeyFileName)
}

// Box manages a dedicated private AEAD key file inside the proxy state directory.
type Box struct {
	dir    string
	mu     sync.Mutex
	loaded bool
	aead   cipher.AEAD
}

func New(stateDir string) *Box {
	return &Box{dir: stateDir}
}

// ValidateExisting checks any existing custody key file without creating one.
func (b *Box) ValidateExisting() error {
	if b == nil || b.dir == "" {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.loaded {
		return nil
	}
	root, err := openStateRoot(b.dir)
	if err != nil {
		return err
	}
	defer root.Close()
	data, err := readKey(root)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer clear(data)
	aead, err := parseKey(data)
	if err != nil {
		return err
	}
	b.aead = aead
	b.loaded = true
	return nil
}

// Seal encrypts a structured signing secret and binds its name and format in AAD.
func (b *Box) Seal(name, format, plaintext string) ([]byte, error) {
	if name == "" || !IsStructured(format) || plaintext == "" {
		return nil, errors.New("structured secret encryption requires name, structured format, and value")
	}
	aead, err := b.ensureAEAD(true)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("generate secret nonce: %w", err)
	}
	out := make([]byte, 1+len(nonce), 1+len(nonce)+len(plaintext)+aead.Overhead())
	out[0] = cipherVersion
	copy(out[1:], nonce)
	return aead.Seal(out, nonce, []byte(plaintext), aad(name, format)), nil
}

// Open authenticates and decrypts a structured secret. It never creates a missing key.
func (b *Box) Open(name, format string, ciphertext []byte) (string, error) {
	if name == "" || !IsStructured(format) {
		return "", errors.New("invalid structured secret metadata")
	}
	aead, err := b.ensureAEAD(false)
	if err != nil {
		return "", err
	}
	minLen := 1 + aead.NonceSize() + aead.Overhead()
	if len(ciphertext) < minLen || ciphertext[0] != cipherVersion {
		return "", errors.New("corrupt encrypted secret")
	}
	nonce := ciphertext[1 : 1+aead.NonceSize()]
	body := ciphertext[1+aead.NonceSize():]
	plain, err := aead.Open(nil, nonce, body, aad(name, format))
	if err != nil {
		return "", errors.New("could not decrypt structured secret")
	}
	if len(plain) == 0 {
		return "", errors.New("empty encrypted secret")
	}
	return string(plain), nil
}

func aad(name, format string) []byte {
	return []byte("proxy-secret-v1\x00" + name + "\x00" + format)
}

func (b *Box) ensureAEAD(create bool) (cipher.AEAD, error) {
	if b == nil {
		return nil, errors.New("secret custody key unavailable")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.loaded {
		return b.aead, nil
	}
	root, err := openStateRoot(b.dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	data, err := readKey(root)
	if errors.Is(err, os.ErrNotExist) {
		if !create {
			return nil, errors.New("secret custody key is missing")
		}
		generated, genErr := generateKey()
		if genErr != nil {
			return nil, fmt.Errorf("generate secret custody key: %w", genErr)
		}
		defer clear(generated)
		if err = publishKey(root, generated); err != nil {
			return nil, err
		}
		data, err = readKey(root)
	}
	if err != nil {
		return nil, err
	}
	defer clear(data)
	aead, err := parseKey(data)
	if err != nil {
		return nil, err
	}
	b.aead = aead
	b.loaded = true
	return aead, nil
}

func openStateRoot(dir string) (*os.Root, error) {
	if dir == "" {
		return nil, errors.New("secret custody requires a state directory")
	}
	info, err := os.Lstat(filepath.Clean(dir))
	if err != nil {
		return nil, fmt.Errorf("inspect secret custody directory: %w", err)
	}
	if !info.IsDir() || fileprivacy.CheckDir(info) != nil {
		return nil, errors.New("secret custody directory must be a private non-symlink directory")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open secret custody directory: %w", err)
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, errors.New("secret custody directory changed while opening")
	}
	return root, nil
}

func readKey(root *os.Root) ([]byte, error) {
	info, err := root.Lstat(KeyFileName)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || fileprivacy.CheckFile(info) != nil || info.Size() != int64(keyFileLen) {
		return nil, errors.New("secret custody key must be a valid private regular file")
	}
	file, err := root.Open(KeyFileName)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(info, opened) || fileprivacy.CheckFile(opened) != nil {
		return nil, errors.New("secret custody key changed while opening")
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(keyFileLen)+1))
	if err != nil {
		return nil, err
	}
	if len(data) != keyFileLen {
		clear(data)
		return nil, errors.New("secret custody key is malformed")
	}
	return data, nil
}

func generateKey() ([]byte, error) {
	var raw [keyRawBytes]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	defer clear(raw[:])
	buf := make([]byte, keyFileLen)
	copy(buf, keyHeader)
	hex.Encode(buf[len(keyHeader):len(keyHeader)+keyRawBytes*2], raw[:])
	buf[keyFileLen-1] = '\n'
	return buf, nil
}

func parseKey(data []byte) (cipher.AEAD, error) {
	if len(data) != keyFileLen || !bytes.HasPrefix(data, []byte(keyHeader)) || data[len(data)-1] != '\n' {
		return nil, errors.New("secret custody key is malformed")
	}
	var raw [keyRawBytes]byte
	defer clear(raw[:])
	n, err := hex.Decode(raw[:], data[len(keyHeader):len(data)-1])
	if err != nil || n != keyRawBytes {
		return nil, errors.New("secret custody key is malformed")
	}
	block, err := aes.NewCipher(raw[:])
	if err != nil {
		return nil, errors.New("could not initialize secret custody cipher")
	}
	return cipher.NewGCM(block)
}

// publishKey writes and syncs a private key file using Link's no-replace
// semantics so concurrent initializers agree on one durable key without ever
// replacing an existing file or symlink.
func publishKey(root *os.Root, data []byte) error {
	name := ".secret-custody-" + rand.Text()
	file, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, fileprivacy.FileMode)
	if err != nil {
		return fmt.Errorf("create secret custody key: %w", err)
	}
	defer root.Remove(name)
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return fmt.Errorf("write secret custody key: %w", err)
	}
	if closeErr != nil {
		return fmt.Errorf("close secret custody key: %w", closeErr)
	}
	if err := root.Link(name, KeyFileName); err != nil && !errors.Is(err, os.ErrExist) {
		return fmt.Errorf("publish secret custody key: %w", err)
	}
	if runtime.GOOS != "windows" {
		dir, err := root.Open(".")
		if err != nil {
			return fmt.Errorf("open secret custody directory: %w", err)
		}
		defer dir.Close()
		if err := dir.Sync(); err != nil {
			return fmt.Errorf("sync secret custody directory: %w", err)
		}
	}
	return nil
}
