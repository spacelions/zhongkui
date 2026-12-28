-- This migration adds the runs table that records every review attempt before
-- zk starts it, along with the process, output, and posting details needed to
-- pick up where it left off after a restart. Rows are never deleted. One
-- index looks up a pull request's history, and the partial unique index keeps
-- only one running attempt per pull request and role while posting waits free.
create table if not exists runs (
	id text primary key check (id <> ''),
	repository text not null collate nocase check (repository <> ''),
	number integer not null check (number > 0),
	role text not null check (role <> ''),
	round integer not null check (round > 0),
	vendor text not null,
	model text not null,
	head_sha text not null,
	criteria text not null,
	main_sha text not null,
	form_version integer not null check (form_version >= 0),
	state text not null check (
		state in ('running', 'posting', 'completed', 'failed', 'cancelled')
	),
	reason text not null,
	verdict text not null,
	worktree_path text not null,
	output_path text not null,
	pid integer not null check (pid >= 0),
	proc_start text not null,
	session_id integer not null check (session_id >= 0),
	conversation text not null,
	started_at text not null,
	deadline_at text not null,
	ended_at text not null,
	result_json text not null,
	marker text not null unique check (marker <> ''),
	post_attempts integer not null check (post_attempts >= 0),
	post_sent_at text not null,
	next_post_at text not null,
	review_url text not null
) strict;
create index if not exists runs_pull_request
	on runs (repository, number);
create unique index if not exists runs_running
	on runs (repository, number, role)
	where state = 'running';
