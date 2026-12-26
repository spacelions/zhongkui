-- Pull requests, by what people type to name one. closed says why one is not
-- open any more, or is empty.
create table if not exists pull_requests (
	repository text collate nocase,
	number integer,
	closed text not null,
	pull_request text not null,
	primary key (repository, number)
) strict;
