-- What the client wrote when they reported this row. Only the client and their
-- trainer read it.
ALTER TABLE session_ledger ADD COLUMN client_note text NOT NULL DEFAULT '' CHECK (char_length(client_note) <= 200);
