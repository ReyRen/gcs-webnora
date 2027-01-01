package database

import (
	"database/sql"
	"fmt"
	"strings"

	"github.com/Tencent/WeKnora/migrations"
	"github.com/golang-migrate/migrate/v4"
)

// From upstream PG 137 / SQLite 53 onwards our migration numbers are offset
// by the three platform migrations. Import upstream databases atomically:
// confirm their lineage, apply the missing platform schema, and translate the
// version without replaying upstream ALTER statements on existing user data.
// SQLite 52 also has a legacy fork variant that predates the credential vault.
func reconcilePlatformSSO(dsn string, sqliteDB *sql.DB, m *migrate.Migrate) error {
	sqlite := sqliteDB != nil
	version, dirty, err := m.Version()
	if err == migrate.ErrNilVersion || (err == nil && dirty) {
		return nil
	}
	if err != nil {
		return err
	}

	legacySQLite := sqlite && version == 52
	fsys, dir, first, lastUpstream := migrations.VersionedFS, "versioned", uint(137), uint(149)
	if sqlite {
		fsys, dir, first, lastUpstream = migrations.SQLiteFS, "sqlite", 53, 62
	}
	if !legacySQLite && (version < first || version > lastUpstream) {
		return nil
	}

	db := sqliteDB
	if !sqlite {
		connDSN, _, err := parsePostgresMigrateConfig(dsn)
		if err != nil {
			return err
		}
		db, err = sql.Open("postgres", connDSN)
		if err != nil {
			return err
		}
		defer func() { _ = db.Close() }()
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var current uint
	if !sqlite {
		if _, err := tx.Exec("LOCK TABLE schema_migrations IN ACCESS EXCLUSIVE MODE"); err != nil {
			return err
		}
	}
	if err := tx.QueryRow("SELECT version, dirty FROM schema_migrations").Scan(&current, &dirty); err != nil {
		return err
	}
	if current != version || dirty {
		return fmt.Errorf("migration state changed during platform SSO reconciliation")
	}

	var hasSSOColumn, hasIMIndex, hasPlatformTables bool
	if sqlite {
		err = tx.QueryRow("SELECT EXISTS (SELECT 1 FROM pragma_table_info('auth_tokens')"+
			" WHERE name = 'platform_sso_session_id'),"+
			" EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'index' AND tbl_name = 'im_channel_sessions'"+
			" AND name = 'idx_channel_lookup' AND sql LIKE '%thread_id = %'),"+
			" EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name IN"+
			" ('platform_sso_identities','platform_sso_sessions','platform_storage_bindings','user_model_reference_policy'))").
			Scan(&hasSSOColumn, &hasIMIndex, &hasPlatformTables)
	} else {
		err = tx.QueryRow("SELECT EXISTS (SELECT 1 FROM information_schema.columns"+
			" WHERE table_schema = current_schema()"+
			" AND table_name = 'auth_tokens' AND column_name = 'platform_sso_session_id'),"+
			" EXISTS (SELECT 1 FROM pg_indexes WHERE schemaname = current_schema()"+
			" AND tablename = 'im_channel_sessions'"+
			" AND indexname = 'idx_channel_lookup' AND indexdef LIKE '%thread_id%'),"+
			" EXISTS (SELECT 1 FROM information_schema.tables WHERE table_schema = current_schema() AND table_name IN"+
			" ('platform_sso_identities','platform_sso_sessions','platform_storage_bindings','user_model_reference_policy'))").
			Scan(&hasSSOColumn, &hasIMIndex, &hasPlatformTables)
	}
	if err != nil {
		return err
	}
	if legacySQLite {
		if !hasSSOColumn {
			return nil
		}
	} else {
		if hasSSOColumn {
			return nil
		}
		if !hasIMIndex || hasPlatformTables {
			return fmt.Errorf("cannot identify platform or upstream schema at migration %d", version)
		}
	}

	names := []string{"platform_sso", "platform_storage_bindings", "user_model_reference_policy"}
	if legacySQLite {
		names = names[:1]
	}
	for i, name := range names {
		content, err := fsys.ReadFile(fmt.Sprintf("%s/%06d_%s.up.sql", dir, first+uint(i), name))
		if err != nil {
			return err
		}
		script := string(content)
		if legacySQLite {
			const addColumn = "ALTER TABLE auth_tokens ADD COLUMN platform_sso_session_id TEXT;"
			if strings.Count(script, addColumn) != 1 {
				return fmt.Errorf("unexpected platform SSO compatibility migration")
			}
			script = strings.Replace(script, addColumn, "", 1)
		}
		if _, err := tx.Exec(script); err != nil {
			return fmt.Errorf("reconcile %s schema: %w", name, err)
		}
	}
	result, err := tx.Exec("UPDATE schema_migrations SET version = version + $1 WHERE version = $2 AND dirty = false",
		len(names), version)
	if err != nil {
		return err
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected != 1 {
		return fmt.Errorf("expected one migration record, updated %d", affected)
	}
	return tx.Commit()
}
