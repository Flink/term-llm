package legacyconfig

import (
	"encoding/json"
	"fmt"

	"github.com/term-llm/term-llm/internal/app/proxy/routeconfig"
	"github.com/term-llm/term-llm/internal/sqliteutil"
)

const EmptyProviderConfig = `{"routes":[],"providers":{}}`

func MigrateProviderFamilies(tx sqliteutil.Executor, file *routeconfig.Config, validate func(routeconfig.Config) error) error {
	var data string
	var rename bool
	var err error
	if file == nil {
		data, rename, err = migrateStoredProxyConfig(tx, validate)
	} else {
		data = EmptyProviderConfig
		rename, err = checkFileProxyUpgrade(tx, *file)
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`CREATE TABLE secrets_v9 (name TEXT PRIMARY KEY, value TEXT NOT NULL);
		INSERT INTO secrets_v9 (name,value) SELECT name,value FROM secrets;
		DROP TABLE secrets;
		ALTER TABLE secrets_v9 RENAME TO secrets;`); err != nil {
		return fmt.Errorf("rebuild secrets: %w", err)
	}
	if _, err := tx.Exec("UPDATE configuration SET data=? WHERE id=1", data); err != nil {
		return fmt.Errorf("write stored provider configuration: %w", err)
	}
	if _, err := tx.Exec("UPDATE accounts SET kind='claude-bin' WHERE kind='claude-code'"); err != nil {
		return fmt.Errorf("rename Claude account kind: %w", err)
	}
	if rename {
		return renameLiveClaudeRoutes(tx)
	}
	return nil
}

func migrateStoredProxyConfig(tx sqliteutil.Executor, validate func(routeconfig.Config) error) (string, bool, error) {
	var old string
	if err := tx.QueryRow("SELECT data FROM configuration WHERE id=1").Scan(&old); err != nil {
		return "", false, fmt.Errorf("read v8 configuration: %w", err)
	}
	kinds, err := migrationAccountKinds(tx)
	if err != nil {
		return "", false, err
	}
	data, renames, err := Migrate([]byte(old), kinds)
	if err != nil {
		return "", false, err
	}
	var c routeconfig.Config
	if json.Unmarshal(data, &c) != nil {
		return "", false, fmt.Errorf("could not decode migrated configuration; check the stored route and provider fields")
	}
	if err := validate(c); err != nil {
		return "", false, fmt.Errorf("invalid migrated configuration; fix the configuration with the previous build: %w", err)
	}
	return string(data), renames.ClaudeRoute, nil
}

func migrationAccountKinds(tx sqliteutil.Executor) (map[string]string, error) {
	rows, err := tx.Query("SELECT name,kind FROM accounts")
	if err != nil {
		return nil, fmt.Errorf("read v8 account kinds: %w", err)
	}
	defer rows.Close()
	kinds := map[string]string{}
	for rows.Next() {
		var name, kind string
		if err := rows.Scan(&name, &kind); err != nil {
			return nil, fmt.Errorf("read v8 account kind: %w", err)
		}
		kinds[name] = kind
	}
	return kinds, rows.Err()
}

func checkFileProxyUpgrade(tx sqliteutil.Executor, file routeconfig.Config) (bool, error) {
	var old, canonical bool
	for _, r := range file.Routes {
		old = old || r.Name == "claude-code"
		canonical = canonical || r.Name == "claude-bin" && r.Profile == "claude-bin"
		if err := CheckLegacyAllow(r.Name, r.Allow); err != nil {
			return false, err
		}
		for _, rule := range r.Rules {
			if err := CheckLegacyAllow(r.Name, rule.Allow); err != nil {
				return false, err
			}
		}
	}
	if old || !canonical {
		return false, nil
	}
	var refs bool
	err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM grants WHERE route='claude-code')
		OR EXISTS(SELECT 1 FROM claude_shared_enrollment WHERE route='claude-code')`).Scan(&refs)
	return refs, err
}

func renameLiveClaudeRoutes(tx sqliteutil.Executor) error {
	if _, err := tx.Exec("UPDATE grants SET route='claude-bin' WHERE route='claude-code'"); err != nil {
		return fmt.Errorf("could not move grants from claude-code to claude-bin; remove any conflicting grants before upgrading: %w", err)
	}
	if _, err := tx.Exec("UPDATE claude_shared_enrollment SET route='claude-bin' WHERE route='claude-code'"); err != nil {
		return fmt.Errorf("move Claude enrolments to claude-bin: %w", err)
	}
	var old string
	if err := tx.QueryRow("SELECT data FROM money_settings WHERE id=1").Scan(&old); err != nil {
		return fmt.Errorf("read money settings: %w", err)
	}
	data, err := RenameClaudeMoneyRates([]byte(old))
	if err != nil {
		return err
	}
	if string(data) == old {
		return nil
	}
	if _, err := tx.Exec("UPDATE money_settings SET data=? WHERE id=1", string(data)); err != nil {
		return fmt.Errorf("rename Claude money rates: %w", err)
	}
	return nil
}

func MigrateProviderLabelsV11(tx sqliteutil.Executor) error {
	var data string
	if err := tx.QueryRow("SELECT data FROM configuration WHERE id=1").Scan(&data); err != nil {
		return fmt.Errorf("read stored provider labels: %w", err)
	}
	patch, err := ProviderLabelPatchV11([]byte(data))
	if err != nil || patch == nil {
		return err
	}
	if _, err := tx.Exec("UPDATE configuration SET data=json_patch(data, ?) WHERE id=1", string(patch)); err != nil {
		return fmt.Errorf("write provider label updates: %w", err)
	}
	return nil
}
