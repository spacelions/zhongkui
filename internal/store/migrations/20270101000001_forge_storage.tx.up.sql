create table if not exists forge_polls (
	name text primary key,
	value text not null
) strict;
delete from pull_requests;
drop table if exists github_polls;
update state set value = json_set(value, '$.followedSince', json((
	select json_group_object(key, json_extract(state.value, '$.answered'))
	from json_each(state.value, '$.followedSince'))))
where name = 'github'
	and case when json_valid(value) then
		json_type(value, '$.followedSince') = 'object'
		and json_type(value, '$.answered') = 'text'
		and json_extract(value, '$.answered') not in ('', '0001-01-01T00:00:00Z')
	else 0 end;
