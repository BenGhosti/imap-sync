-- Track the last accepted TOTP time step to prevent code replay.
ALTER TABLE users ADD COLUMN totp_last_step INTEGER NOT NULL DEFAULT 0;
