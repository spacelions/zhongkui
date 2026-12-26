-- Each change of an issue or a pull request, whatever service it comes from:
-- item is that service's own key. Nothing here is changed or deleted. 0 and the
-- empty text stand for none.
create table if not exists changes (
	id integer primary key,
	service text not null check (service <> ''),
	item text not null check (item <> ''),
	kind text not null,
	old_value text not null,
	new_value text not null,
	who text not null,
	through_program integer not null,
	happened text not null,
	noticed text not null,
	link text not null
) strict;
create index if not exists changes_item on changes (service, item);
