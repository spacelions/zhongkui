package testutil

// FakeGh stands in for gh, so that no test reaches the machine's own login.
// It notes its arguments and GH_HOST, the host it is asked for, in
// $WORK/gh.log. It is logged in to the hosts in FAKE_GH_HOSTS, separated by
// spaces, or to every host when FAKE_GH_HOSTS holds a lone *: for one of them
// it prints FAKE_GH_TOKEN. For any other host, or
// when the token is empty or not set, it fails as gh does without a login.
// FAKE_GH_TOKEN may hold several tokens, separated by spaces: each call
// prints the next one, counted by the lines in gh.log, and the last one
// stays. Without WORK it fails at once, like the other fakes.
const FakeGh = `#!/bin/sh
[ -n "$WORK" ] || exit 99
printf '%s GH_HOST=%s\n' "$*" "$GH_HOST" >> "$WORK/gh.log"
case " $FAKE_GH_HOSTS " in
*" * "* | *" ${GH_HOST:-none} "*) ;;
*) FAKE_GH_TOKEN= ;;
esac
if [ -z "$FAKE_GH_TOKEN" ]; then
	echo "no oauth token found for $GH_HOST" >&2
	exit 1
fi
calls=$(wc -l < "$WORK/gh.log")
set -- $FAKE_GH_TOKEN
while [ "$calls" -gt 1 ] && [ $# -gt 1 ]; do
	shift
	calls=$((calls - 1))
done
printf '%s\n' "$1"
`
