-- What the GitHub part keeps of its last poll, as JSON by name: seen, the
-- marks of what it saw, and main, each followed repository's main metadata.
create table if not exists github_polls (
	name text primary key,
	value text not null
) strict;
