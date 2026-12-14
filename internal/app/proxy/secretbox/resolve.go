package secretbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Ref declares a file-backed or stored secret in proxy configuration.
type Ref struct {
	File   string `json:"file,omitempty" yaml:"file,omitempty"`
	Stored string `json:"stored,omitempty" yaml:"stored,omitempty"`
	Format string `json:"format,omitempty" yaml:"format,omitempty"`
}

// ValidTextValue reports whether value is an ordinary single-line static secret.
func ValidTextValue(value string) bool {
	return value != "" && len(value) <= 16<<10 && !strings.ContainsAny(value, "\r\n\x00")
}

// ForbiddenFile protects both path spellings and inode aliases. Directory
// protection includes symlinked directory aliases; ordinary operator file
// secrets remain supported.
func ForbiddenFile(path string, info os.FileInfo, protected []string) bool {
	abs, _ := filepath.Abs(path)
	resolved, _ := filepath.EvalSymlinks(abs)
	for _, candidate := range protected {
		if candidate == "" {
			continue
		}
		other, _ := filepath.Abs(candidate)
		if abs == other || strings.HasPrefix(abs, other+string(filepath.Separator)) {
			return true
		}
		st, err := os.Stat(candidate)
		if err != nil {
			continue
		}
		if os.SameFile(st, info) {
			return true
		}
		if st.IsDir() {
			dir, _ := filepath.EvalSymlinks(other)
			if dir != "" && (resolved == dir || strings.HasPrefix(resolved, dir+string(filepath.Separator))) {
				return true
			}
		}
	}
	return false
}

// Resolve expands declared file and stored secret references while enforcing
// format compatibility, private-file bounds, and protected-path exclusions.
func Resolve(
	refs map[string]Ref,
	stored map[string]Entry,
	adminFile string,
	fileMode bool,
	protected []string,
	validName func(string) bool,
	readPrivate func(string, int64) ([]byte, error),
	validateStructured func(format, value string) error,
) (map[string]Entry, error) {
	out := make(map[string]Entry)
	protected = append(append([]string(nil), protected...), adminFile)
	for name, ref := range refs {
		if !validName(name) {
			return nil, fmt.Errorf("invalid secret name")
		}
		if (ref.File == "") == (ref.Stored == "") {
			return nil, fmt.Errorf("secret %s needs exactly one source", name)
		}
		if ref.Stored != "" && ref.Stored != name {
			return nil, fmt.Errorf("stored secret reference must match its declared name")
		}
		format, err := NormalizeFormat(ref.Format)
		if err != nil {
			return nil, fmt.Errorf("secret %s: %w", name, err)
		}
		if ref.File != "" {
			if !fileMode {
				return nil, fmt.Errorf("file secret references are operator-only")
			}
			info, e := os.Stat(ref.File)
			if e != nil || ForbiddenFile(ref.File, info, protected) {
				return nil, fmt.Errorf("secret file unavailable or forbidden")
			}
			b, e := readPrivate(ref.File, 16<<10)
			if e != nil {
				return nil, e
			}
			value := strings.TrimRight(string(b), "\r\n")
			if value == "" {
				return nil, fmt.Errorf("credential file must contain a nonempty secret")
			}
			if IsStructured(format) {
				if err := validateStructured(format, value); err != nil {
					return nil, fmt.Errorf("secret %s: %w", name, err)
				}
				out[name] = Entry{Value: value, Format: format}
			} else {
				out[name] = Entry{Value: value}
			}
			continue
		}
		v, ok := stored[ref.Stored]
		if !ok {
			continue
		}
		vf, err := NormalizeFormat(v.Format)
		if err != nil {
			return nil, fmt.Errorf("secret %s: %w", name, err)
		}
		if ref.Format != "" && format != vf {
			return nil, fmt.Errorf("secret %s format %q does not match stored format %q", name, format, vf)
		}
		if !IsStructured(vf) {
			v.Format = ""
		}
		out[name] = v
	}
	// UI-managed stored secrets are implicitly declared and never exported as values.
	if !fileMode {
		for name, v := range stored {
			vf, err := NormalizeFormat(v.Format)
			if err != nil {
				return nil, fmt.Errorf("secret %s: %w", name, err)
			}
			if !IsStructured(vf) {
				v.Format = ""
			}
			out[name] = v
		}
	}
	return out, nil
}

// PrepareWrite validates a create or replace secret request, forbids format
// downgrades or in-place format changes, and updates the candidate stored map.
func PrepareWrite(
	name, value, rawFormat string,
	replace bool,
	stored map[string]Entry,
	validateStructured func(format, value string) error,
) (int, error) {
	prev, exists := stored[name]
	if exists && !replace {
		return 409, errors.New("Secret name already exists; use Replace to rotate its value explicitly")
	}
	if !exists && replace {
		return 409, errors.New("Secret no longer exists; refresh before replacing it")
	}
	format, err := NormalizeFormat(rawFormat)
	if err != nil {
		return 400, err
	}
	if exists {
		prevFormat, err := NormalizeFormat(prev.Format)
		if err != nil {
			return 503, errors.New("Stored secret format is invalid")
		}
		if rawFormat == "" {
			format = prevFormat
		} else if format != prevFormat {
			return 409, errors.New("Secret format cannot be changed in place; delete and recreate it instead")
		}
	}
	if IsStructured(format) {
		if err := validateStructured(format, value); err != nil {
			return 400, err
		}
	} else if !ValidTextValue(value) {
		return 400, errors.New("Enter a nonempty single-line secret (maximum 16 KiB)")
	}
	if !exists && len(stored) >= 256 {
		return 409, errors.New("Secret limit reached")
	}
	entry := Entry{Value: value}
	if IsStructured(format) {
		entry.Format = format
	}
	stored[name] = entry
	return 0, nil
}
