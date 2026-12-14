package secretbox

import (
	"database/sql"
	"errors"
	"fmt"
)

// SchemaV14 adds write-only AEAD-encrypted custody for JSON/PEM signing secrets
// in a separate table so legacy text secrets stay intact and signed secrets can
// never appear in the static secrets table on downgrade.
const SchemaV14 = `
CREATE TABLE structured_secrets (name TEXT PRIMARY KEY, format TEXT NOT NULL CHECK(format IN ('json','pem')), ciphertext BLOB NOT NULL CHECK(length(ciphertext) > 0));
`

type Entry struct {
	Value  string
	Format string
}

// LoadAll returns both legacy text secrets and decrypted structured signing secrets.
func LoadAll(db *sql.DB, box *Box) (map[string]Entry, error) {
	out := map[string]Entry{}
	rows, err := db.Query("SELECT name,value FROM secrets")
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var name, value string
		if err := rows.Scan(&name, &value); err != nil {
			rows.Close()
			return nil, err
		}
		out[name] = Entry{Value: value}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	srows, err := db.Query("SELECT name,format,ciphertext FROM structured_secrets")
	if err != nil {
		return nil, err
	}
	defer srows.Close()
	for srows.Next() {
		var name, format string
		var ciphertext []byte
		if err := srows.Scan(&name, &format, &ciphertext); err != nil {
			return nil, err
		}
		if _, dup := out[name]; dup {
			return nil, fmt.Errorf("duplicate secret custody entry %q", name)
		}
		if !IsStructured(format) {
			return nil, fmt.Errorf("invalid structured secret format %q", format)
		}
		plain, err := box.Open(name, format, ciphertext)
		if err != nil {
			return nil, fmt.Errorf("open structured secret %q: %w", name, err)
		}
		out[name] = Entry{Value: plain, Format: format}
	}
	return out, srows.Err()
}

// WriteTextTx inserts or replaces an ordinary static text secret.
// It refuses to overwrite or downgrade an existing structured signing secret.
func WriteTextTx(tx *sql.Tx, name, value string, replace bool) error {
	inText, inStruct, err := secretPresence(tx, name)
	if err != nil {
		return err
	}
	if inStruct {
		return errors.New("cannot downgrade structured signing secret to text")
	}
	if replace {
		if !inText {
			return errors.New("secret does not exist")
		}
		_, err = tx.Exec("UPDATE secrets SET value=? WHERE name=?", value, name)
		return err
	}
	if inText {
		return errors.New("secret already exists")
	}
	_, err = tx.Exec("INSERT INTO secrets (name,value) VALUES(?,?)", name, value)
	return err
}

// WriteStructuredTx inserts or replaces an encrypted structured signing secret.
// In-place replacement must preserve the stored format.
func WriteStructuredTx(tx *sql.Tx, name, format string, ciphertext []byte, replace bool) error {
	if !IsStructured(format) || len(ciphertext) == 0 {
		return errors.New("structured secret requires json or pem format and ciphertext")
	}
	inText, inStruct, err := secretPresence(tx, name)
	if err != nil {
		return err
	}
	if inText {
		return errors.New("cannot replace static text secret with structured signing secret")
	}
	if replace {
		if !inStruct {
			return errors.New("secret does not exist")
		}
		res, err := tx.Exec("UPDATE structured_secrets SET ciphertext=? WHERE name=? AND format=?", ciphertext, name, format)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return errors.New("structured secret format cannot be changed in place")
		}
		return nil
	}
	if inStruct {
		return errors.New("secret already exists")
	}
	_, err = tx.Exec("INSERT INTO structured_secrets (name,format,ciphertext) VALUES(?,?,?)", name, format, ciphertext)
	return err
}

// Commit applies a secret create/replace/delete atomically with grant
// reconciliation and configuration revision update.
func Commit(
	db *sql.DB,
	box *Box,
	name string,
	entry Entry,
	deleting, replace bool,
	revision int64,
	reconcile func(*sql.Tx) (int64, error),
) (int64, error) {
	var sealed []byte
	if !deleting && IsStructured(entry.Format) {
		var err error
		if sealed, err = box.Seal(name, entry.Format, entry.Value); err != nil {
			return 0, err
		}
	}
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	switch {
	case deleting:
		err = DeleteTx(tx, name)
	case IsStructured(entry.Format):
		err = WriteStructuredTx(tx, name, entry.Format, sealed, replace)
	default:
		err = WriteTextTx(tx, name, entry.Value, replace)
	}
	if err != nil {
		return 0, err
	}
	var dropped int64
	if reconcile != nil {
		if dropped, err = reconcile(tx); err != nil {
			return 0, err
		}
	}
	if _, err = tx.Exec("UPDATE configuration SET revision=? WHERE id=1", revision); err != nil {
		return 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, err
	}
	return dropped, nil
}

// DeleteTx removes a secret from whichever custody table holds it.
func DeleteTx(tx *sql.Tx, name string) error {
	if _, err := tx.Exec("DELETE FROM secrets WHERE name=?", name); err != nil {
		return err
	}
	_, err := tx.Exec("DELETE FROM structured_secrets WHERE name=?", name)
	return err
}

func secretPresence(tx *sql.Tx, name string) (inText, inStruct bool, err error) {
	err = tx.QueryRow(
		"SELECT EXISTS(SELECT 1 FROM secrets WHERE name=?), EXISTS(SELECT 1 FROM structured_secrets WHERE name=?)",
		name, name,
	).Scan(&inText, &inStruct)
	return inText, inStruct, err
}
