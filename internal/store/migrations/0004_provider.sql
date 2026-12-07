-- Provider abstraction: IMAP (default) or the Zoho Mail REST API.
-- secret_enc holds provider-specific credentials (Zoho: client id, secret and
-- refresh token as sealed JSON). zoho_dc is the data centre (eu, com, in, ...).

ALTER TABLE accounts ADD COLUMN provider TEXT NOT NULL DEFAULT 'imap';
ALTER TABLE accounts ADD COLUMN secret_enc BLOB NOT NULL DEFAULT X'';
ALTER TABLE accounts ADD COLUMN zoho_dc TEXT NOT NULL DEFAULT '';
ALTER TABLE accounts ADD COLUMN zoho_account_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_accounts_provider ON accounts(provider);

-- Zoho folders are addressed by an opaque folder id, not by IMAP name.
ALTER TABLE folders ADD COLUMN remote_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_folders_remote ON folders(account_id, remote_id);

-- The Zoho API has no IMAP UIDs. remote_id stores the provider message id so
-- a message is indexed at most once per folder.
ALTER TABLE messages ADD COLUMN remote_id TEXT NOT NULL DEFAULT '';

CREATE INDEX IF NOT EXISTS idx_messages_remote ON messages(folder_id, remote_id);
