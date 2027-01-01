package database

import (
	"database/sql"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Tencent/WeKnora/migrations"
	"github.com/golang-migrate/migrate/v4"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func TestSQLitePlatformSSOUpgradePaths(t *testing.T) {
	root := sqliteRepoRoot(t)
	for _, state := range []string{
		"fresh", "upstream", "upstream-im", "upstream-latest", "prior-fork", "deployed", "legacy", "legacy-url",
	} {
		t.Run(state, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "sso.db")
			opts := MigrationOptions{SQLiteDBPath: path}
			if state != "fresh" {
				version := 52
				if state == "legacy" || state == "legacy-url" {
					version = 51
				} else if state == "prior-fork" {
					version = 55
				} else if state == "deployed" {
					version = 58
				}
				require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", MigrationOptions{
					SQLiteDBPath: path, MigrationsDir: stageSQLiteMigrationsUpTo(t, version),
				}))
			}
			// Compatibility upgrades must work from the binary alone.
			chdirAndRestore(t, t.TempDir())
			db := openSQLiteDB(t, path)
			if state == "legacy" || state == "legacy-url" {
				legacy, err := os.ReadFile(filepath.Join(root, "internal/database/testdata/platform_sso_legacy.sqlite.sql"))
				require.NoError(t, err)
				_, err = db.Exec(string(legacy))
				require.NoError(t, err)
				_, err = db.Exec("UPDATE schema_migrations SET version=52")
				require.NoError(t, err)
				insertPlatformSSOSentinel(t, db)
			}
			if state == "upstream" || state == "upstream-im" || state == "upstream-latest" {
				insertVaultSentinel(t, db)
			}
			if state == "upstream-im" {
				seedUpstreamMigrations(t, db, migrations.SQLiteFS, "sqlite", 53, 53)
			}
			if state == "upstream-latest" {
				seedUpstreamMigrations(t, db, migrations.SQLiteFS, "sqlite", 53, 62)
			}
			if state == "prior-fork" || state == "deployed" {
				insertPlatformSSOSentinel(t, db)
				insertPlatformBindingsSentinel(t, db)
			}
			if state == "deployed" || state == "upstream-latest" {
				insertKnowledgeSentinels(t, db)
			}
			dsn := "sqlite3://unused"
			if state == "legacy-url" {
				dsn, opts = "sqlite3://"+path, MigrationOptions{}
			}
			require.NoError(t, RunMigrationsWithOptions(dsn, opts))
			require.NoError(t, RunMigrationsWithOptions(dsn, opts), "restarting is idempotent")
			version, dirty := sqliteMigrationState(t, db)
			require.Equal(t, latestEmbeddedMigrationVersion(t, migrations.SQLiteFS, "sqlite"), version)
			require.False(t, dirty)
			require.True(t, sqliteTableExists(t, db, "credential_vault_items"))
			require.True(t, sqliteTableExists(t, db, "platform_sso_identities"))
			require.True(t, sqliteTableExists(t, db, "platform_storage_bindings"))
			require.True(t, sqliteTableExists(t, db, "user_model_reference_policy"))
			require.True(t, sqliteTableExists(t, db, "asynq_signing_key"))
			require.True(t, sqliteColumnExists(t, db, "auth_tokens", "platform_sso_session_id"))
			if state == "legacy" || state == "legacy-url" {
				requirePlatformSSOSentinel(t, db)
			}
			if state == "upstream" || state == "upstream-im" || state == "upstream-latest" {
				requireVaultSentinel(t, db)
			}
			if state == "prior-fork" || state == "deployed" {
				requirePlatformSSOSentinel(t, db)
				requirePlatformBindingsSentinel(t, db)
			}
			if state == "deployed" || state == "upstream-latest" {
				requireKnowledgeSentinels(t, db)
			}
		})
	}
}

func TestSQLitePlatformUpgradeRollsBackWhenVersionWriteFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "atomic.db")
	opts := MigrationOptions{SQLiteDBPath: path, MigrationsDir: stageSQLiteMigrationsUpTo(t, 52)}
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", opts))
	db := openSQLiteDB(t, path)
	seedUpstreamMigrations(t, db, migrations.SQLiteFS, "sqlite", 53, 55)
	insertKnowledgeSentinels(t, db)
	_, err := db.Exec(`CREATE TRIGGER simulate_failure BEFORE UPDATE ON schema_migrations
		BEGIN SELECT RAISE(ABORT, 'version write failed'); END;`)
	require.NoError(t, err)
	opts.MigrationsDir = ""
	require.ErrorContains(t, RunMigrationsWithOptions("sqlite3://unused", opts), "version write failed")
	version, dirty := sqliteMigrationState(t, db)
	require.Equal(t, 55, version)
	require.False(t, dirty)
	require.False(t, sqliteColumnExists(t, db, "auth_tokens", "platform_sso_session_id"))
	require.False(t, sqliteTableExists(t, db, "platform_storage_bindings"))
	require.False(t, sqliteTableExists(t, db, "user_model_reference_policy"))
	requireKnowledgeSentinels(t, db)
	_, err = db.Exec("DROP TRIGGER simulate_failure")
	require.NoError(t, err)
	require.NoError(t, RunMigrationsWithOptions("sqlite3://unused", opts))
	requireKnowledgeSentinels(t, db)
}

func TestPostgresPlatformSSOUpgradePaths(t *testing.T) {
	dsn := os.Getenv("WEKNORA_MIGRATION_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("set a disposable PostgreSQL DSN to run migration integration tests")
	}
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer admin.Close()
	root := sqliteRepoRoot(t)
	chdirAndRestore(t, root)
	for _, state := range []string{
		"fresh", "upstream", "upstream-im", "upstream-latest", "prior-fork", "deployed", "legacy",
	} {
		t.Run(state, func(t *testing.T) {
			// Each path uses a new database; never reset the database in the DSN.
			name := fmt.Sprintf("weknora_merge_test_%s_%d", state, time.Now().UnixNano())
			_, err := admin.Exec("CREATE DATABASE " + pq.QuoteIdentifier(name))
			require.NoError(t, err)
			t.Cleanup(func() {
				_, err := admin.Exec("DROP DATABASE " + pq.QuoteIdentifier(name) + " WITH (FORCE)")
				require.NoError(t, err)
			})
			testURL := *u
			testURL.Path = "/" + name
			testDSN := testURL.String()
			db, err := sql.Open("postgres", testDSN)
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			if state != "fresh" {
				m, err := migrate.New("file://migrations/versioned", testDSN)
				require.NoError(t, err)
				version := uint(136)
				if state == "legacy" {
					version = 135
				} else if state == "prior-fork" {
					version = 139
				} else if state == "deployed" {
					version = 145
				}
				require.NoError(t, m.Migrate(version))
				_, closeErr := m.Close()
				require.NoError(t, closeErr)
			}
			if state == "legacy" {
				legacy, err := os.ReadFile(filepath.Join(root, "internal/database/testdata/platform_sso_legacy.postgres.sql"))
				require.NoError(t, err)
				_, err = db.Exec(string(legacy))
				require.NoError(t, err)
				_, err = db.Exec("UPDATE schema_migrations SET version=136")
				require.NoError(t, err)
				insertPlatformSSOSentinel(t, db)
			}
			if state == "upstream" || state == "upstream-im" || state == "upstream-latest" {
				insertVaultSentinel(t, db)
			}
			if state == "upstream-im" {
				seedUpstreamMigrations(t, db, migrations.VersionedFS, "versioned", 137, 137)
			}
			if state == "upstream-latest" {
				seedUpstreamMigrations(t, db, migrations.VersionedFS, "versioned", 137, 149)
			}
			if state == "prior-fork" || state == "deployed" {
				insertPlatformSSOSentinel(t, db)
				insertPlatformBindingsSentinel(t, db)
			}
			if state == "deployed" || state == "upstream-latest" {
				insertKnowledgeSentinels(t, db)
			}
			require.NoError(t, RunMigrationsWithOptions(testDSN, MigrationOptions{}))
			require.NoError(t, RunMigrationsWithOptions(testDSN, MigrationOptions{}))
			var version int
			var dirty bool
			require.NoError(t, db.QueryRow("SELECT version,dirty FROM schema_migrations").Scan(&version, &dirty))
			require.Equal(t, latestVersionedMigration(t, root), version)
			require.False(t, dirty)
			var tables int
			require.NoError(t, db.QueryRow(`SELECT count(*) FROM information_schema.tables
				WHERE table_schema='public' AND table_name IN (
				'platform_sso_identities','platform_sso_sessions','credential_vault_items','platform_storage_bindings',
				'user_model_reference_policy','asynq_signing_key'
				)`).Scan(&tables))
			require.Equal(t, 6, tables)
			if state == "legacy" {
				requirePlatformSSOSentinel(t, db)
			}
			if state == "upstream" || state == "upstream-im" || state == "upstream-latest" {
				requireVaultSentinel(t, db)
			}
			if state == "prior-fork" || state == "deployed" {
				requirePlatformSSOSentinel(t, db)
				requirePlatformBindingsSentinel(t, db)
			}
			if state == "deployed" || state == "upstream-latest" {
				requireKnowledgeSentinels(t, db)
			}
		})
	}
}

// Reproduce upstream's schema and release number without applying the platform
// scripts. Directly replaying an existing wiki_pages ALTER would fail.
func seedUpstreamMigrations(t *testing.T, db *sql.DB, fsys fs.FS, dir string, first, last int) {
	t.Helper()
	for v := first; v <= last; v++ {
		files, err := fs.Glob(fsys, fmt.Sprintf("%s/%06d_*.up.sql", dir, v+3))
		require.NoError(t, err)
		require.Len(t, files, 1)
		content, err := fs.ReadFile(fsys, files[0])
		require.NoError(t, err)
		_, err = db.Exec(string(content))
		require.NoError(t, err, files[0])
	}
	_, err := db.Exec("UPDATE schema_migrations SET version = $1", last)
	require.NoError(t, err)
}

func insertKnowledgeSentinels(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO knowledge_bases(id,tenant_id,name,embedding_model_id,summary_model_id)
VALUES ('kb',7,'existing','embed-user','summary-user');
INSERT INTO knowledges(id,tenant_id,knowledge_base_id,type,title,source,file_path)
VALUES ('doc',7,'kb','document','existing','manual','owner/original.pdf');
INSERT INTO chunks(id,tenant_id,knowledge_base_id,knowledge_id,content,chunk_index,start_at,end_at)
VALUES ('chunk',7,'kb','doc','preserved',0,0,9);`)
	require.NoError(t, err)
	seedWikiProgressMigrationSentinels(t, db)
}

func requireKnowledgeSentinels(t *testing.T, db *sql.DB) {
	t.Helper()
	var count int
	err := db.QueryRow(`SELECT count(*) FROM knowledge_bases kb
JOIN knowledges k ON kb.id=k.knowledge_base_id AND k.tenant_id=kb.tenant_id
JOIN chunks c ON c.knowledge_id=k.id AND c.tenant_id=k.tenant_id AND c.knowledge_base_id=kb.id
WHERE kb.tenant_id=7 AND kb.embedding_model_id='embed-user' AND kb.summary_model_id='summary-user'
AND k.file_path='owner/original.pdf' AND c.content='preserved'
AND kb.deleted_at IS NULL AND k.deleted_at IS NULL AND c.deleted_at IS NULL`).Scan(&count)
	require.NoError(t, err)
	require.Equal(t, 1, count)
	assertWikiProgressMigrationSentinels(t, db)
}

func insertPlatformBindingsSentinel(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.Exec("INSERT INTO platform_storage_bindings(tenant_id,provider,subject)" +
		" VALUES (7,'https://sso.invalid','446')")
	require.NoError(t, err)
	_, err = db.Exec("UPDATE user_model_reference_policy SET policy_version=1 WHERE id=1")
	require.NoError(t, err)
}

func requirePlatformBindingsSentinel(t *testing.T, db *sql.DB) {
	t.Helper()
	var owner string
	require.NoError(t, db.QueryRow("SELECT subject FROM platform_storage_bindings WHERE tenant_id=7").Scan(&owner))
	require.Equal(t, "446", owner)
	var version int
	require.NoError(t, db.QueryRow("SELECT policy_version FROM user_model_reference_policy WHERE id=1").Scan(&version))
	require.Equal(t, 1, version)
}

func insertPlatformSSOSentinel(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO users(id,username,email,password_hash) VALUES ('existing-user','existing-user','existing@example.invalid','unused-hash');
INSERT INTO platform_sso_identities(provider,subject,user_id) VALUES ('https://sso.invalid','446','existing-user');
INSERT INTO platform_sso_sessions(id,provider,subject,user_id,access_token,refresh_token,expires_at,checked_at)
VALUES ('existing-session','https://sso.invalid','446','existing-user','encrypted-access','encrypted-refresh',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP);
INSERT INTO auth_tokens(id,user_id,token,token_type,expires_at,platform_sso_session_id)
VALUES ('existing-token','existing-user','local-token','access_token',CURRENT_TIMESTAMP,'existing-session')`)
	require.NoError(t, err)
}

func requirePlatformSSOSentinel(t *testing.T, db *sql.DB) {
	t.Helper()
	var user, access, refresh, session string
	require.NoError(t, db.QueryRow("SELECT user_id FROM platform_sso_identities WHERE subject='446'").Scan(&user))
	require.Equal(t, "existing-user", user)
	require.NoError(t, db.QueryRow("SELECT access_token,refresh_token FROM platform_sso_sessions WHERE id='existing-session'").Scan(&access, &refresh))
	require.Equal(t, "encrypted-access", access)
	require.Equal(t, "encrypted-refresh", refresh)
	require.NoError(t, db.QueryRow("SELECT platform_sso_session_id FROM auth_tokens WHERE id='existing-token'").Scan(&session))
	require.Equal(t, "existing-session", session)
}

func insertVaultSentinel(t *testing.T, db *sql.DB) {
	t.Helper()
	_, err := db.Exec(`INSERT INTO credential_vault_items(id,tenant_id,user_id,title,site,username,secret_ciphertext,created_at,updated_at)
VALUES ('vault-item',7,'existing-user','Login','example.invalid','account','encrypted-secret',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`)
	require.NoError(t, err)
}

func requireVaultSentinel(t *testing.T, db *sql.DB) {
	t.Helper()
	var secret string
	require.NoError(t, db.QueryRow("SELECT secret_ciphertext FROM credential_vault_items WHERE id='vault-item'").Scan(&secret))
	require.Equal(t, "encrypted-secret", secret)
}
