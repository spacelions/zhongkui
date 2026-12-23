package testutil

// FakeGh stands in for gh, so that no test reaches the machine's own login.
// It notes its arguments and GH_HOST, the host it is asked for, in
// $WORK/gh.log. It is logged in to the hosts in FAKE_GH_HOSTS, separated by
// spaces: for one of them it prints FAKE_GH_TOKEN. For any other host, or
// when the token is empty or not set, it fails as gh does without a login.
const FakeGh = `#!/bin/sh
printf '%s GH_HOST=%s\n' "$*" "$GH_HOST" >> "$WORK/gh.log"
case " $FAKE_GH_HOSTS " in
*" ${GH_HOST:-none} "*) ;;
*) FAKE_GH_TOKEN= ;;
esac
if [ -z "$FAKE_GH_TOKEN" ]; then
	echo "no oauth token found for $GH_HOST" >&2
	exit 1
fi
printf '%s\n' "$FAKE_GH_TOKEN"
`
