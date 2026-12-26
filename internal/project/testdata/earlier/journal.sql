-- The tables of host-journal.db that are read, as its schema made them.
PRAGMA journal_mode = WAL;
PRAGMA application_id = 1296583217;
PRAGMA user_version = 1;
CREATE TABLE sessions (
	session  TEXT PRIMARY KEY,
	head     INTEGER NOT NULL,
	cut      INTEGER NOT NULL DEFAULT 0,
	snapshot BLOB,
	CHECK (cut >= 0 AND head >= cut AND (cut = 0) = (snapshot IS NULL))
) STRICT;
CREATE TABLE records (
	session    TEXT NOT NULL,
	seq        INTEGER NOT NULL,
	schema     INTEGER NOT NULL,
	host_epoch TEXT NOT NULL,
	generation INTEGER NOT NULL,
	run        TEXT NOT NULL,
	task       TEXT NOT NULL,
	turn       TEXT NOT NULL,
	call       TEXT NOT NULL,
	kind       TEXT NOT NULL,
	at         INTEGER NOT NULL,
	payload    BLOB NOT NULL,
	PRIMARY KEY (session, seq)
) STRICT;
CREATE TABLE transcript (
	session        TEXT NOT NULL,
	transcript_seq INTEGER NOT NULL,
	seq            INTEGER NOT NULL,
	PRIMARY KEY (session, transcript_seq),
	UNIQUE (session, seq)
) STRICT, WITHOUT ROWID;
INSERT INTO sessions(session, head) VALUES ('marshal.conversations', 5), ('chat-1', 9), ('chat-work', 1);
INSERT INTO records VALUES
	('marshal.conversations', 1, 1, 'e', 1, '', '', '', '', 'conversation', 1767225600000000000, CAST('{"id":"chat-1","provider":"claude","generation":1,"role":"marshal"}' AS BLOB)),
	('marshal.conversations', 2, 1, 'e', 1, '', '', '', '', 'conversation', 1767225601000000000, CAST('{"id":"chat-1","provider":"claude","provider_session":"in-both","generation":1,"title":"Its own title","role":"marshal"}' AS BLOB)),
	('marshal.conversations', 3, 1, 'e', 1, '', '', 'chat-1', '', 'conversation.name', 1767225602000000000, CAST('My name for it' AS BLOB)),
	('marshal.conversations', 4, 1, 'e', 1, '', '', '', '', 'conversation', 1767225603000000000, CAST('{"id":"chat-work","provider":"codex","generation":1,"role":"worker"}' AS BLOB)),
	('marshal.conversations', 5, 1, 'e', 1, '', '', '', '', 'conversation', 1767225603000000000, CAST('{"id":' AS BLOB)),
	('chat-work', 1, 1, 'e', 1, '', '', 't', '', 'transcript.turn', 1767225604000000000, CAST('{"turn":"t","state":"running","text":"Do the task"}' AS BLOB)),
	('chat-1', 1, 1, 'e', 1, '', '', 't1', '', 'transcript.turn', 1767225610000000000, CAST('{"turn":"t1","state":"queued","text":"What is in the box?"}' AS BLOB)),
	('chat-1', 2, 1, 'e', 1, '', '', 't1', '', 'transcript.turn', 1767225611000000000, CAST('{"turn":"t1","state":"running","text":"What is in the box?"}' AS BLOB)),
	('chat-1', 3, 1, 'e', 1, '', '', 't1', '', 'transcript.event', 1767225612000000000, CAST('{"turn":"t1","event":"tool_use","tool":"c1","tool_name":"Read","detail":"box.txt"}' AS BLOB)),
	('chat-1', 4, 1, 'e', 1, '', '', 't1', '', 'transcript.event', 1767225613000000000, CAST('{"turn":"t1","event":"text_delta","message":"m1","text":"A red "}' AS BLOB)),
	('chat-1', 5, 1, 'e', 1, '', '', 't1', '', 'transcript.event', 1767225614000000000, CAST('{"turn":"t1","event":"text_delta","message":"m1","text":"bal"}' AS BLOB)),
	('chat-1', 6, 1, 'e', 1, '', '', 't1', '', 'transcript.event', 1767225615000000000, CAST('{"turn":"t1","event":"text","message":"m1","text":"A red ball."}' AS BLOB)),
	('chat-1', 7, 1, 'e', 1, '', '', 't1', '', 'transcript.event', 1767225616000000000, CAST('{"turn":"t1","event":"text_delta","message":"m2","text":"And a "}' AS BLOB)),
	('chat-1', 8, 1, 'e', 1, '', '', 't1', '', 'transcript.event', 1767225617000000000, CAST('{"turn":"t1","event":"text_delta","message":"m2","text":"kite."}' AS BLOB)),
	('chat-1', 9, 1, 'e', 1, '', '', 't1', '', 'transcript.event', 1767225618000000000, CAST('{"turn":"t1","event":"result"}' AS BLOB));
INSERT INTO transcript VALUES
	('chat-1', 1, 1), ('chat-1', 2, 2), ('chat-1', 3, 3), ('chat-1', 4, 4), ('chat-1', 5, 5),
	('chat-1', 6, 6), ('chat-1', 7, 7), ('chat-1', 8, 8), ('chat-1', 9, 9), ('chat-work', 1, 1);
