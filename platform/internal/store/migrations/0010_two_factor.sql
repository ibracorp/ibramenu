-- The secret that the authenticator app and IBRAMENU share, encrypted with the
-- key file. NULL: two-factor codes are off. totp_last_step is the newest
-- 30-second step whose code was accepted, so that no code works twice.
ALTER TABLE users ADD COLUMN totp_secret BLOB;
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;

-- Each recovery code signs in once when the phone is lost. Only hashes are kept.
CREATE TABLE recovery_codes (
    user_id   INTEGER NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    code_hash BLOB NOT NULL,
    used_at   INTEGER,
    PRIMARY KEY (user_id, code_hash)
) STRICT;
