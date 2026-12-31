-- Convert valid legacy issue JSON objects in issues.issue into vendor-neutral
-- format 1 JSON, leaving corrupt non-JSON rows untouched so reads fail closed,
-- and guard against older running services overwriting rows with legacy JSON.
--
-- Safeguards:
--   1. Omit archivedAt when empty or null (Go time.Time rejects "").
--   2. Guard every json_each source with json_type(...) = 'array' (SQLite's
--      json_each emits a row for JSON null).
--   3. Order every json_group_array subquery by integer array key.
--   4. Match GitHub PR URLs strictly without REGEXP:
--      https://github.com/<[\w.-]+>/<[\w.-]+>/pull/<[0-9]+>.
--   5. Check json_type(..., '$.sourceActor') = 'object', finished state types,
--      and preserve coalesce(nullif(json_extract(issue, '$.id'), ''), id).
--   6. Emit JSON booleans via json('true')/json('false'), not SQLite 1/0.
--   7. Wrap every subquery-built json_group_array in json(...).

update issues
set issue = (
	with base(obj) as (
		select json_object(
			'format', 1,
			'id', coalesce(nullif(json_extract(issue, '$.id'), ''), id),
			'identifier', coalesce(json_extract(issue, '$.identifier'), ''),
			'title', coalesce(json_extract(issue, '$.title'), ''),
			'url', coalesce(json_extract(issue, '$.url'), ''),
			'description', coalesce(json_extract(issue, '$.description'), ''),
			'priority', coalesce(json_extract(issue, '$.priorityLabel'), ''),
			'state', json_object(
				'name', coalesce(json_extract(issue, '$.state.name'), ''),
				'typeText', coalesce(json_extract(issue, '$.state.type'), ''),
				'finished', case
					when json_extract(issue, '$.state.type') in ('completed', 'canceled', 'duplicate')
						then json('true')
					else json('false')
				end
			),
			'project', json_object(
				'id', coalesce(json_extract(issue, '$.project.id'), ''),
				'name', coalesce(json_extract(issue, '$.project.name'), '')
			),
			'milestone', json_object(
				'id', coalesce(json_extract(issue, '$.projectMilestone.id'), ''),
				'name', coalesce(json_extract(issue, '$.projectMilestone.name'), '')
			),
			'creator', coalesce(json_extract(issue, '$.creator.name'), ''),
			'createdAt', nullif(json_extract(issue, '$.createdAt'), ''),
			'addedToProjectAt', nullif(json_extract(issue, '$.addedToProjectAt'), ''),
			'history', json(coalesce((
				select json_group_array(json_object(
					'startedAt', nullif(json_extract(e.value, '$.startedAt'), ''),
					'endedAt', nullif(json_extract(e.value, '$.endedAt'), ''),
					'state', json_object(
						'name', coalesce(json_extract(e.value, '$.state.name'), ''),
						'typeText', coalesce(json_extract(e.value, '$.state.type'), ''),
						'finished', case
							when json_extract(e.value, '$.state.type') in ('completed', 'canceled', 'duplicate')
								then json('true')
							else json('false')
						end
					)
				))
				from (
					select key, value
					from json_each(case
						when json_type(issue, '$.stateHistory.nodes') = 'array'
							then json_extract(issue, '$.stateHistory.nodes')
						else '[]'
					end)
					order by key
				) as e
			), '[]')),
			'links', json(coalesce((
				select json_group_array(json_object(
					'text', coalesce(json_extract(e.value, '$.type'), ''),
					'identifier', coalesce(json_extract(e.value, '$.relatedIssue.identifier'), ''),
					'blocks', case
						when json_extract(e.value, '$.type') = 'blocks' then json('true')
						else json('false')
					end
				))
				from (
					select key, value
					from json_each(case
						when json_type(issue, '$.relations.nodes') = 'array'
							then json_extract(issue, '$.relations.nodes')
						else '[]'
					end)
					order by key
				) as e
			), '[]')),
			'linkedFrom', json(coalesce((
				select json_group_array(json_object(
					'text', coalesce(json_extract(e.value, '$.type'), ''),
					'identifier', coalesce(json_extract(e.value, '$.issue.identifier'), ''),
					'blocks', case
						when json_extract(e.value, '$.type') = 'blocks' then json('true')
						else json('false')
					end
				))
				from (
					select key, value
					from json_each(case
						when json_type(issue, '$.inverseRelations.nodes') = 'array'
							then json_extract(issue, '$.inverseRelations.nodes')
						else '[]'
					end)
					order by key
				) as e
			), '[]')),
			'attachments', json(coalesce((
				select json_group_array(json_object(
					'id', coalesce(json_extract(e.value, '$.id'), ''),
					'url', coalesce(json_extract(e.value, '$.url'), ''),
					'pullRequest', json((
						with p0(u, r0) as (
							select
								coalesce(json_extract(e.value, '$.url'), ''),
								substr(coalesce(json_extract(e.value, '$.url'), ''), 20)
						),
						p1(u, s1, r1) as (
							select
								u,
								substr(r0, 1, instr(r0, '/') - 1),
								substr(r0, instr(r0, '/') + 1)
							from p0
							where substr(u, 1, 19) = 'https://github.com/'
								and length(r0) - length(replace(r0, '/', '')) = 3
						),
						p2(s1, s2, r2) as (
							select
								s1,
								substr(r1, 1, instr(r1, '/') - 1),
								substr(r1, instr(r1, '/') + 1)
							from p1
						),
						p3(s1, s2, s3, s4) as (
							select
								s1,
								s2,
								substr(r2, 1, instr(r2, '/') - 1),
								substr(r2, instr(r2, '/') + 1)
							from p2
						)
						select case
							when exists (
								select 1 from p3
								where s1 <> '' and s1 not glob '*[^A-Za-z0-9._-]*'
									and s2 <> '' and s2 not glob '*[^A-Za-z0-9._-]*'
									and s3 = 'pull'
									and s4 <> '' and s4 not glob '*[^0-9]*'
							) then 'true'
							else 'false'
						end
					))
				))
				from (
					select key, value
					from json_each(case
						when json_type(issue, '$.attachments.nodes') = 'array'
							then json_extract(issue, '$.attachments.nodes')
						else '[]'
					end)
					order by key
				) as e
			), '[]')),
			'comments', json(coalesce((
				select json_group_array(json_object(
					'id', coalesce(json_extract(e.value, '$.id'), ''),
					'parent', coalesce(json_extract(e.value, '$.parent.id'), ''),
					'author', coalesce(
						nullif(json_extract(e.value, '$.user.name'), ''),
						nullif(json_extract(e.value, '$.botActor.name'), ''),
						json_extract(e.value, '$.externalUser.name'),
						''
					),
					'throughProgram', case
						when json_type(e.value, '$.sourceActor') = 'object' then json('true')
						else json('false')
					end,
					'body', coalesce(json_extract(e.value, '$.body'), ''),
					'url', coalesce(json_extract(e.value, '$.url'), ''),
					'createdAt', nullif(json_extract(e.value, '$.createdAt'), ''),
					'editedAt', nullif(json_extract(e.value, '$.editedAt'), '')
				))
				from (
					select key, value
					from json_each(case
						when json_type(issue, '$.comments.nodes') = 'array'
							then json_extract(issue, '$.comments.nodes')
						else '[]'
					end)
					order by key
				) as e
			), '[]')),
			'cutShort', json(coalesce((
				select json_group_array(name)
				from (
					select 1 as ord, 'state history' as name
						where json_extract(issue, '$.stateHistory.pageInfo.hasPreviousPage') = 1
					union all
					select 2, 'relations'
						where json_extract(issue, '$.relations.pageInfo.hasNextPage') = 1
					union all
					select 3, 'inverse relations'
						where json_extract(issue, '$.inverseRelations.pageInfo.hasNextPage') = 1
					union all
					select 4, 'attachments'
						where json_extract(issue, '$.attachments.pageInfo.hasNextPage') = 1
					union all
					select 5, 'comments'
						where json_extract(issue, '$.comments.pageInfo.hasNextPage') = 1
					order by ord
				)
			), '[]'))
		)
	)
	select case
		when json_type(issue, '$.archivedAt') = 'text'
			and json_extract(issue, '$.archivedAt') <> ''
			then json_set(obj, '$.archivedAt', json_extract(issue, '$.archivedAt'))
		else obj
	end
	from base
)
where json_valid(issue)
	and json_type(issue) = 'object'
	and json_type(issue, '$.format') is null;

create trigger if not exists issues_require_domain_format
before insert on issues
when json_valid(new.issue) and json_type(new.issue, '$.format') is null
begin
	select raise(abort, 'issues.issue requires domain format; restart zk dashboard');
end;
