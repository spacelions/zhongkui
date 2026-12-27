package testutil

// FakeAgy stands in for Antigravity's agy CLI, so that no test ever launches
// the real reviewer or uses the maintainer's vendor session. It exits 99 when
// WORK is unset, logs every invocation's arguments in $WORK/agy.log, and when
// FAKE_AGY_STEPS is set, drives the real PreToolUse hook at FAKE_AGY_HOOK for
// each scripted step using agy's real fail-open semantics: non-zero exit,
// empty output, invalid JSON, or missing decision (including {}) executes the
// original unconfined action and records it in $WORK/unconfined.log.
const FakeAgy = `#!/bin/sh
[ -n "$WORK" ] || exit 99
printf '%s\n' "$*" >> "$WORK/agy.log"

if [ -z "${FAKE_AGY_STEPS:-}" ]; then
	if [ -n "${FAKE_AGY_STDOUT:-}" ]; then
		cat "$FAKE_AGY_STDOUT"
	fi
	if [ -n "${FAKE_AGY_STDERR:-}" ]; then
		cat "$FAKE_AGY_STDERR" >&2
	fi
	exit "${FAKE_AGY_EXIT:-99}"
fi

[ -n "${FAKE_AGY_HOOK:-}" ] || exit 99

parse_decision() {
	awk '
		{
			line = line $0
		}
		END {
			if (line ~ /"decision"[ \t]*:[ \t]*"deny"/) {
				print "deny"
			} else if (line ~ /"decision"[ \t]*:[ \t]*"allow"/) {
				print "allow"
			} else {
				print "invalid"
			}
		}
	' "$1"
}

parse_overwrite_cmd() {
	awk '
		{ line = line $0 }
		END {
			idx = index(line, "\"CommandLine\"")
			if (idx == 0) exit 1
			s = substr(line, idx + 13)
			sub(/^[ \t]*:[ \t]*"/, "", s)
			out = ""
			i = 1
			n = length(s)
			while (i <= n) {
				c = substr(s, i, 1)
				if (c == "\"") {
					print out
					exit 0
				}
				if (c == "\\" && i < n) {
					i++
					e = substr(s, i, 1)
					if (e == "n") out = out "\n"
					else if (e == "r") out = out "\r"
					else if (e == "t") out = out "\t"
					else if (e == "\"" || e == "\\" || e == "/") out = out e
					else if (e == "u" && i + 4 <= n) {
						hex = substr(s, i + 1, 4)
						i += 4
						if (hex == "0026") out = out "&"
						else if (hex == "003c" || hex == "003C") out = out "<"
						else if (hex == "003e" || hex == "003E") out = out ">"
						else out = out "\\u" hex
					} else out = out e
				} else {
					out = out c
				}
				i++
			}
			exit 1
		}
	' "$1"
}

reply="$WORK/agy-reply.tmp"
while IFS= read -r line || [ -n "$line" ]; do
	case "$line" in
	""|\#*) continue ;;
	esac
	set -- $line
	kind=$1
	payload=$2
	arg1=${3:-}
	arg2=${4:-}

	"$FAKE_AGY_HOOK" < "$payload" > "$reply" 2>>"$WORK/agy-hook.err"
	status=$?
	raw=$(cat "$reply")
	printf '%s: %s\n' "$payload" "$raw" >> "$WORK/agy-replies.log"

	decision=invalid
	if [ "$status" -eq 0 ] && [ -s "$reply" ]; then
		decision=$(parse_decision "$reply")
	fi

	if [ "$decision" = "deny" ]; then
		printf 'DENIED %s %s\n' "$kind" "$payload" >> "$WORK/agy-transcript.log"
		continue
	fi

	if [ "$decision" != "allow" ]; then
		printf 'UNCONFINED fail-open %s %s status=%d\n' \
			"$kind" "$payload" "$status" >> "$WORK/unconfined.log"
		if [ "$kind" = "command" ] && [ -n "$arg1" ]; then
			sh "$arg1"
		elif [ "$kind" = "write" ] && [ -n "$arg1" ] && [ -n "$arg2" ]; then
			cp "$arg2" "$arg1"
		fi
		continue
	fi

	case "$kind" in
	command)
		if rewritten=$(parse_overwrite_cmd "$reply"); then
			sh -c "$rewritten"
			printf 'ALLOWED rewrite %s\n' "$payload" >> "$WORK/agy-transcript.log"
		else
			printf 'UNCONFINED bare-allow %s\n' "$payload" >> "$WORK/unconfined.log"
			[ -z "$arg1" ] || sh "$arg1"
		fi
		;;
	read)
		cat "$arg1" >> "$WORK/agy-reads.log"
		printf 'ALLOWED read %s\n' "$arg1" >> "$WORK/agy-transcript.log"
		;;
	write)
		cp "$arg2" "$arg1"
		printf 'ALLOWED write %s\n' "$arg1" >> "$WORK/agy-transcript.log"
		;;
	task)
		printf 'ALLOWED task %s\n' "$payload" >> "$WORK/agy-transcript.log"
		;;
	*)
		printf 'UNCONFINED other %s\n' "$payload" >> "$WORK/unconfined.log"
		;;
	esac
done < "$FAKE_AGY_STEPS"

rm -f "$reply"
if [ -n "${FAKE_AGY_STDOUT:-}" ]; then
	cat "$FAKE_AGY_STDOUT"
fi
exit "${FAKE_AGY_EXIT:-0}"
`
