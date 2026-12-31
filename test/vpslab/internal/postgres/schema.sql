-- Only for the fresh lab database. Run once as the owner of that database.
BEGIN;
CREATE TABLE profiles (
    login_key text PRIMARY KEY,
    display_name text NOT NULL,
    password_hash bytea NOT NULL
);
CREATE TABLE profile_identity (
    login_key text PRIMARY KEY REFERENCES profiles(login_key) ON DELETE CASCADE,
    user_id text NOT NULL UNIQUE
);
CREATE TABLE logins (
    digest text PRIMARY KEY,
    login_key text NOT NULL REFERENCES profiles ON DELETE CASCADE,
    expires_at bigint NOT NULL
);
CREATE INDEX logins_owner ON logins(login_key);
CREATE INDEX logins_expiry ON logins(expires_at);
CREATE TABLE active_grants (
    id text PRIMARY KEY,
    login_digest text NOT NULL REFERENCES logins ON DELETE CASCADE,
    session_id text NOT NULL,
    valid_until_ms bigint NOT NULL
);
CREATE INDEX active_grants_login ON active_grants(login_digest);
CREATE TABLE bookmarks (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    owner text NOT NULL REFERENCES profiles,
    author text NOT NULL,
    operation_id text NOT NULL,
    body text NOT NULL,
    sent_at bigint NOT NULL,
    UNIQUE (owner, author, operation_id)
);
CREATE TABLE room_messages (
    id bigint PRIMARY KEY,
    author text NOT NULL,
    operation_id text NOT NULL,
    body text NOT NULL,
    sent_at bigint NOT NULL,
    UNIQUE (author, operation_id)
);

-- Chat.Watch polls WHERE id > cursor. nextval() alone can publish N+1 before
-- N commits, permanently skipping N. Serialize only this one room's appends.
CREATE TABLE room_cursor (
    singleton boolean PRIMARY KEY CHECK (singleton),
    last_id bigint NOT NULL
);
INSERT INTO room_cursor VALUES (true, 0);

CREATE FUNCTION append_message(grant_id text, sender text, op text, content text)
RETURNS TABLE(message_id bigint, original_body text, timestamp_ms bigint, created boolean)
LANGUAGE plpgsql VOLATILE AS $$
BEGIN
    PERFORM last_id FROM room_cursor WHERE singleton FOR UPDATE;
    -- Hold the grant through commit. Logout and revocation delete that row.
    PERFORM a.id FROM active_grants a
      JOIN logins l ON l.digest = a.login_digest
      JOIN profiles p ON p.login_key = l.login_key
      WHERE a.id = grant_id AND p.display_name = sender
        AND l.expires_at > extract(epoch FROM clock_timestamp())
        AND a.valid_until_ms > 1000 * extract(epoch FROM clock_timestamp())
      FOR SHARE OF a;
    IF NOT FOUND THEN RETURN; END IF;

    SELECT m.id, m.body, m.sent_at INTO message_id, original_body, timestamp_ms
        FROM room_messages m WHERE m.author = sender AND m.operation_id = op;
    IF FOUND THEN
        created := false;
    ELSE
        UPDATE room_cursor SET last_id = last_id + 1 WHERE singleton RETURNING last_id INTO message_id;
        original_body := content;
        timestamp_ms := floor(1000 * extract(epoch FROM clock_timestamp()));
        INSERT INTO room_messages VALUES (message_id, sender, op, content, timestamp_ms);
        created := true;
    END IF;
    RETURN NEXT;
END
$$;
COMMIT;
