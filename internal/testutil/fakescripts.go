package testutil

// The fake programs that stand in for nix and golangci-lint in the
// end-to-end tests. They are shell scripts that read WORK, a directory the
// test sets: the repository's top directory, where they keep their notes.

// FakeNix stands in for nix. It notes its arguments in $WORK/nix.log, with
// the path of a --config file replaced, and takes only
// develop --no-update-lock-file -c <program> [<argument>...], run from
// $WORK. It runs the program without Nix, with FAKE_NIX_SHELL set to 1.
const FakeNix = `#!/bin/sh
printf '%s\n' "$*" |
	sed 's/--config=.*\.yml/--config=<copy>.yml/' >> "$WORK/nix.log"
if [ "$1" != develop ] || [ "$2" != --no-update-lock-file ] ||
	[ "$3" != -c ]; then
	echo "fake nix: unexpected arguments: $*" >&2
	exit 99
fi
if [ "$(pwd -P)" != "$(cd "$WORK" && pwd -P)" ]; then
	echo "fake nix: not in the top directory: $(pwd -P)" >&2
	exit 99
fi
shift 3
export FAKE_NIX_SHELL=1
exec "$@"
`

// FailingNix is a nix that cannot enter the dev shell. It notes its
// arguments in $WORK/nix.log, writes the file nix.stderr next to itself to
// stderr, and fails.
const FailingNix = `#!/bin/sh
printf '%s\n' "$*" >> "$WORK/nix.log"
cat "$(dirname "$0")/nix.stderr" >&2
exit 1
`

// BrokenNix is a nix that cannot start: its interpreter does not exist.
const BrokenNix = "#!/nonexistent/sh\n"

// BreakingNix is a nix that runs once and then cannot start: it notes its
// arguments in $WORK/nix.log and replaces itself with BrokenNix.
const BreakingNix = `#!/bin/sh
printf '%s\n' "$*" >> "$WORK/nix.log"
printf '#!/nonexistent/sh\n' > "$0.new"
chmod 755 "$0.new"
mv "$0.new" "$0"
`

// FakeGolangciLint stands in for golangci-lint. It fails unless FakeNix
// started it. It notes its arguments in lint.log in the directory it runs
// in, with the path of the --config file replaced, and keeps a copy of that
// file there, in lint-config.yml, and its path, in lint-config-path.txt.
// Then it writes the files in $WORK that LINT_STDOUT and LINT_STDERR name,
// if any, to stdout and stderr, and exits with LINT_CODE.
const FakeGolangciLint = `#!/bin/sh
if [ "$FAKE_NIX_SHELL" != 1 ]; then
	echo 'fake golangci-lint: not started by the fake nix' >&2
	exit 98
fi
for arg in "$@"; do
	case $arg in
	--config=*.yml)
		cp "${arg#--config=}" lint-config.yml
		printf '%s\n' "${arg#--config=}" > lint-config-path.txt
		arg='--config=<copy>.yml'
		;;
	esac
	printf '%s\n' "$arg" >> lint.log
done
if [ -n "$LINT_STDOUT" ]; then
	cat "$WORK/$LINT_STDOUT"
fi
if [ -n "$LINT_STDERR" ]; then
	cat "$WORK/$LINT_STDERR" >&2
fi
exit "$LINT_CODE"
`

// FakeSandboxExec stands in for macOS's sandbox-exec in normal unit and e2e
// tests so both macOS and Linux CI exercise try.sh without invoking Seatbelt.
const FakeSandboxExec = `#!/bin/sh
if [ "$#" -lt 3 ] || [ "$1" != "-f" ]; then
	echo "fake sandbox-exec: unexpected arguments: $*" >&2
	exit 99
fi
shift 2
exec "$@"
`
