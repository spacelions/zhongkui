// Isolated git configuration and clean environment for zk's bare copies and
// detached review worktrees: strips inherited GIT_* variables, user settings,
// hooks, credential helpers, external diff drivers, filters and submodules.

package git

import (
	"os"
	"path/filepath"
)

// isolatedConfig overrides settings that could run hooks, credential helpers,
// external diff drivers, text conversions, filters or submodules on zk's bare
// copy.
var isolatedConfig = []string{
	"-c", "credential.helper=",
	"-c", "core.hooksPath=" + os.DevNull,
	"-c", "core.fsmonitor=false",
	"-c", "core.symlinks=false",
	"-c", "core.autocrlf=false",
	"-c", "core.quotePath=true",
	"-c", "submodule.recurse=false",
	"-c", "diff.external=",
	"-c", "diff.renames=false",
	"-c", "diff.relative=false",
	"-c", "diff.mnemonicPrefix=false",
	"-c", "diff.noprefix=false",
	"-c", "filter.lfs.process=",
	"-c", "filter.lfs.smudge=",
	"-c", "filter.lfs.clean=",
}

// isolatedEnv builds a clean environment for zk's bare copy with no user
// configuration, prompts, credentials or inherited GIT_* variables. HOME is
// set to dir so libcurl never falls back to reading ~/.netrc via UID.
func isolatedEnv(dir string) []string {
	env := []string{
		"LC_ALL=C",
		"HOME=" + dir,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_ASKPASS=",
		"SSH_ASKPASS=",
		"GCM_INTERACTIVE=never",
		"GIT_CEILING_DIRECTORIES=" + filepath.Dir(dir),
	}
	for _, name := range []string{
		"PATH", "TMPDIR", "SSL_CERT_FILE", "SSL_CERT_DIR", "NIX_SSL_CERT_FILE",
	} {
		if value, ok := os.LookupEnv(name); ok {
			env = append(env, name+"="+value)
		}
	}
	return env
}
