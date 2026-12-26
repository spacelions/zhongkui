-- The tables of the list of open issues. A database that zk made before it had
-- migrations has them already, and passes this one unchanged. A service's
-- answer is kept as one JSON text, and has columns beside it only for what a
-- query looks for.
create table if not exists following (
	repository text collate nocase,
	project text,
	name text not null,
	primary key (repository, project)
) strict;
create table if not exists issues (
	id text primary key check (id <> ''),
	identifier text not null collate nocase,
	project text not null,
	closed text not null,
	issue text not null
) strict;
create table if not exists state (
	name text primary key,
	value text not null
) strict;
