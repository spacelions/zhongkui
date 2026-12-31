package testutil

// FakeSecurity stands in for macOS's security, so that no test reaches the
// machine's own keychain. It notes its arguments, never its standard input,
// in $WORK/security.log, and keeps each entry as a file in $WORK/keychain,
// named after the service. It takes only the three forms that
// internal/auth/keychain uses: -i with one line on standard input that adds a
// generic password and ends with a newline, which it notes with <key> in place
// of the key; find-generic-password, which prints the key; and
// delete-generic-password. A missing entry gives security's message and exit
// code 44. With FAKE_SECURITY_FAIL set, every call prints some text to both
// streams and exits with that code. It exits with code 99 for anything else,
// and when WORK is not set, so that it never writes outside a test's
// directory.
const FakeSecurity = `#!/bin/sh
[ -n "$WORK" ] || exit 99
printf '%s\n' "$*" >> "$WORK/security.log"
if [ -n "$FAKE_SECURITY_FAIL" ]; then
	echo "text on stdout from security"
	echo "text on stderr from security" >&2
	exit "$FAKE_SECURITY_FAIL"
fi
set -f
missing() {
	echo "security: SecKeychainSearchCopyNext: The specified item could not" \
		"be found in the keychain." >&2
	exit 44
}
case "$*" in
-i)
	IFS= read -r line || exit 99
	rest=
	if IFS= read -r rest || [ -n "$rest" ]; then exit 99; fi
	set -- $line
	[ $# -eq 8 ] && [ "$*" = "$line" ] || exit 99
	[ "$1 $2 $3 $4 $5 $7" = "add-generic-password -U -a zk -s -w" ] || exit 99
	case $6 in zk:?*) ;; *) exit 99 ;; esac
	printf '%s\n' "$1 $2 $3 $4 $5 $6 $7 <key>" >> "$WORK/security.log"
	mkdir -p "$WORK/keychain"
	printf '%s\n' "$8" > "$WORK/keychain/$6"
	;;
"find-generic-password -a zk -s zk:"?*" -w")
	[ $# -eq 6 ] || exit 99
	[ -f "$WORK/keychain/$5" ] || missing
	cat "$WORK/keychain/$5"
	;;
"delete-generic-password -a zk -s zk:"?*)
	[ $# -eq 5 ] || exit 99
	[ -f "$WORK/keychain/$5" ] || missing
	rm "$WORK/keychain/$5"
	echo "password has been deleted."
	;;
*)
	exit 99
	;;
esac
`
