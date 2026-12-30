// fakeagy.go holds a shell stand-in for Antigravity's agy CLI used by tests
// so no test runs a real AI reviewer. Given a script of tool calls, it runs
// the real gate hook on each step, mimics agy's fail-open behavior on broken
// replies, requires BypassSandbox on rewritten commands, and writes approved
// file content to disk.

package testutil

import (
	"encoding/json"
	"testing"
)

// AgyHookRequest builds one Antigravity PreToolUse JSON request for tests
// that exercise zk's gate through the real AI front door.
func AgyHookRequest(
	t *testing.T, convID, artDir, toolName string, args map[string]any,
) string {
	t.Helper()
	payload := map[string]any{
		"hookEventName": "PreToolUse",
		"toolCall": map[string]any{
			"name": toolName,
			"args": args,
		},
	}
	if convID != "" {
		payload["conversationId"] = convID
	}
	if artDir != "" {
		payload["artifactDirectoryPath"] = artDir
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// FakeAgy stands in for Antigravity's agy CLI, so that no test ever launches
// the real reviewer or uses the maintainer's vendor session. It exits 99 when
// WORK is unset, logs every invocation's arguments in $WORK/agy.log, and when
// FAKE_AGY_STEPS is set, drives the real PreToolUse hook at FAKE_AGY_HOOK for
// each scripted step using agy's real fail-open semantics: non-zero exit,
// empty output, invalid JSON, or missing decision (including {}) executes the
// original unconfined action and records it in $WORK/unconfined.log. Rewritten
// run_command replies must include boolean overwrite.BypassSandbox: true or
// FakeAgy exits 71 (modeling agy 1.6.4). Allowed write_file calls write the
// actual approved Content field from the payload to the target path.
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

parse_json_string() {
	awk -v target="$2" '
		{ line = line $0 }
		END {
			n = length(line)
			i = 1
			while (i <= n) {
				c = substr(line, i, 1)
				if (c != "\"") { i++; continue }
				i++
				s = ""
				closed = 0
				while (i <= n) {
					c = substr(line, i, 1)
					if (c == "\"") { i++; closed = 1; break }
					if (c == "\\" && i < n) { i++; s = s substr(line, i, 1) }
					else s = s c
					i++
				}
				if (!closed) exit 1
				j = i
				while (j <= n && substr(line, j, 1) ~ /[ \t\r\n]/) j++
				if (substr(line, j, 1) == ":" && s == target) {
					j++
					while (j <= n && substr(line, j, 1) ~ /[ \t\r\n]/) j++
					if (substr(line, j, 1) != "\"") exit 1
					j++
					out = ""
					while (j <= n) {
						c = substr(line, j, 1)
						if (c == "\"") { printf "%s", out; exit 0 }
						if (c == "\\" && j < n) {
							j++
							e = substr(line, j, 1)
							if (e == "n") out = out "\n"
							else if (e == "r") out = out "\r"
							else if (e == "t") out = out "\t"
							else if (e == "\"" || e == "\\" || e == "/") out = out e
							else if (e == "u" && j + 4 <= n) {
								hex = substr(line, j + 1, 4)
								j += 4
								if (hex == "0026") out = out "&"
								else if (hex == "003c" || hex == "003C") out = out "<"
								else if (hex == "003e" || hex == "003E") out = out ">"
								else out = out "\\u" hex
							} else out = out e
						} else {
							out = out c
						}
						j++
					}
					exit 1
				}
			}
			exit 1
		}
	' "$1"
}

is_json_object() {
	awk '
		{ line = line $0 }
		END {
			sub(/^[ \t\r\n]+/, "", line)
			sub(/[ \t\r\n]+$/, "", line)
			if (substr(line, 1, 1) == "{" && substr(line, length(line), 1) == "}") {
				exit 0
			}
			exit 1
		}
	' "$1"
}

has_overwrite_bypass() {
	awk '
		{ line = line $0 }
		END {
			n = length(line)
			i = 1
			depth = 0
			ow_depth = 0
			while (i <= n) {
				c = substr(line, i, 1)
				if (c == "{") { depth++; i++; continue }
				if (c == "}") {
					if (ow_depth > 0 && depth == ow_depth) ow_depth = 0
					depth--; i++; continue
				}
				if (c != "\"") { i++; continue }
				i++
				s = ""
				while (i <= n) {
					c = substr(line, i, 1)
					if (c == "\"") { i++; break }
					if (c == "\\" && i < n) { i++; s = s substr(line, i, 1) }
					else s = s c
					i++
				}
				j = i
				while (j <= n && substr(line, j, 1) ~ /[ \t\r\n]/) j++
				if (substr(line, j, 1) != ":") continue
				j++
				while (j <= n && substr(line, j, 1) ~ /[ \t\r\n]/) j++
				if (depth == 1 && s == "overwrite" && substr(line, j, 1) == "{") {
					ow_depth = 2
					i = j
					continue
				}
				if (ow_depth == 2 && depth == 2 && s == "BypassSandbox") {
					if (substr(line, j, 4) == "true") {
						nxt = substr(line, j + 4, 1)
						if (nxt == "" || nxt ~ /[,} \t\r\n]/) exit 0
					}
					exit 1
				}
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

	"$FAKE_AGY_HOOK" < "$payload" > "$reply" 2>>"$WORK/agy-hook.err"
	status=$?
	raw=$(cat "$reply")
	printf '%s: %s\n' "$payload" "$raw" >> "$WORK/agy-replies.log"

	decision=invalid
	if [ "$status" -eq 0 ] && [ -s "$reply" ] && is_json_object "$reply"; then
		parsed=$(parse_json_string "$reply" "decision" 2>/dev/null)
		case "$parsed" in
		allow|deny) decision=$parsed ;;
		esac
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
		elif [ "$kind" = "write" ] && [ -n "$arg1" ]; then
			parse_json_string "$payload" "Content" > "$arg1"
		fi
		continue
	fi

	case "$kind" in
	command)
		if rewritten=$(parse_json_string "$reply" "CommandLine"); then
			if ! has_overwrite_bypass "$reply"; then
				printf 'REJECTED missing-bypass %s\n' "$payload" \
					>> "$WORK/agy-transcript.log"
				rm -f "$reply"
				exit 71
			fi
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
		parse_json_string "$payload" "Content" > "$arg1" || exit 99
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
