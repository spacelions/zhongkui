#include <errno.h>
#include <libproc.h>
#include <signal.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/sysctl.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

extern int csops(pid_t pid, unsigned int ops, void *useraddr, size_t usersize);
#define CS_OPS_IDENTITY 11

static int contains_bytes(
	const char *hay, size_t hay_len, const char *needle
) {
	size_t nlen = strlen(needle);
	if (nlen == 0) {
		return 1;
	}
	if (hay_len < nlen) {
		return 0;
	}
	for (size_t i = 0; i + nlen <= hay_len; i++) {
		if (memcmp(hay + i, needle, nlen) == 0) {
			return 1;
		}
	}
	return 0;
}

static int list_has_pid(const int *pids, int bytes, pid_t target) {
	if (bytes <= 0) {
		return 0;
	}
	int count = bytes / (int)sizeof(int);
	for (int i = 0; i < count; i++) {
		if (pids[i] == (int)target) {
			return 1;
		}
	}
	return 0;
}

static void write_ready(const char *path, const char *msg) {
	FILE *f = fopen(path, "w");
	if (!f) {
		perror("fopen ready fifo");
		exit(1);
	}
	if (fputs(msg, f) == EOF || fclose(f) != 0) {
		fprintf(stderr, "failed writing ready fifo\n");
		exit(1);
	}
}

static void wait_hold(const char *path) {
	FILE *f = fopen(path, "r");
	if (!f) {
		perror("fopen hold fifo");
		exit(1);
	}
	char buf[32];
	(void)fgets(buf, sizeof(buf), f);
	(void)fclose(f);
}

static int check_one_own(const char *label, pid_t pid, int expect_orphan) {
	struct proc_bsdinfo bsd;
	int ok = 1;
	memset(&bsd, 0, sizeof(bsd));
	for (int attempt = 0; attempt < 100; attempt++) {
		errno = 0;
		int r = proc_pidinfo(pid, PROC_PIDTBSDINFO, 0, &bsd, sizeof(bsd));
		if (r <= 0) {
			fprintf(stderr, "own %s proc_pidinfo failed: r=%d errno=%d\n",
				label, r, errno);
			return 0;
		}
		if (!expect_orphan || bsd.pbi_ppid == 1) {
			break;
		}
		struct timespec ts = {0, 20000000L};
		nanosleep(&ts, NULL);
	}
	if (expect_orphan && bsd.pbi_ppid != 1) {
		fprintf(stderr, "own %s expected ppid=1, got %u\n",
			label, (unsigned)bsd.pbi_ppid);
		ok = 0;
	}

	int mib[4] = {CTL_KERN, KERN_PROC, KERN_PROC_PID, pid};
	struct kinfo_proc kp;
	size_t kplen = sizeof(kp);
	errno = 0;
	if (sysctl(mib, 4, &kp, &kplen, NULL, 0) != 0 || kplen == 0) {
		fprintf(stderr, "own %s kern.proc.pid failed: errno=%d len=%zu\n",
			label, errno, kplen);
		ok = 0;
	}

	char pathbuf[PROC_PIDPATHINFO_MAXSIZE];
	memset(pathbuf, 0, sizeof(pathbuf));
	errno = 0;
	if (proc_pidpath(pid, pathbuf, sizeof(pathbuf)) <= 0) {
		fprintf(stderr, "own %s proc_pidpath failed: errno=%d\n", label, errno);
		ok = 0;
	}

	char csbuf[4096];
	memset(csbuf, 0, sizeof(csbuf));
	errno = 0;
	if (csops(pid, CS_OPS_IDENTITY, csbuf, sizeof(csbuf)) != 0) {
		fprintf(stderr, "own %s csops failed: errno=%d\n", label, errno);
		ok = 0;
	}

	errno = 0;
	if (kill(pid, 0) != 0) {
		fprintf(stderr, "own %s kill(0) failed: errno=%d\n", label, errno);
		ok = 0;
	}
	return ok;
}

static int check_same_sandbox(void) {
	int ok = check_one_own("self", getpid(), 0);

	/* Direct child held alive until checked. */
	int cp[2];
	if (pipe(cp) != 0) {
		perror("pipe child");
		return 0;
	}
	pid_t child = fork();
	if (child < 0) {
		perror("fork child");
		return 0;
	}
	if (child == 0) {
		close(cp[1]);
		char b;
		(void)read(cp[0], &b, 1);
		close(cp[0]);
		_exit(0);
	}
	close(cp[0]);
	if (!check_one_own("child", child, 0)) {
		ok = 0;
	}
	close(cp[1]);
	waitpid(child, NULL, 0);

	/* Reparented orphan grandchild (intermediate parent exits immediately). */
	int op[2];
	int hold[2];
	if (pipe(op) != 0 || pipe(hold) != 0) {
		perror("pipe orphan");
		return 0;
	}
	pid_t mid = fork();
	if (mid < 0) {
		perror("fork mid");
		return 0;
	}
	if (mid == 0) {
		pid_t grand = fork();
		if (grand < 0) {
			_exit(1);
		}
		if (grand == 0) {
			close(op[0]);
			close(hold[1]);
			pid_t me = getpid();
			if (write(op[1], &me, sizeof(me)) != (ssize_t)sizeof(me)) {
				_exit(1);
			}
			close(op[1]);
			char b;
			(void)read(hold[0], &b, 1);
			close(hold[0]);
			_exit(0);
		}
		_exit(0);
	}
	close(op[1]);
	close(hold[0]);
	pid_t orphan = 0;
	ssize_t n = read(op[0], &orphan, sizeof(orphan));
	close(op[0]);
	waitpid(mid, NULL, 0);
	if (n != (ssize_t)sizeof(orphan) || orphan <= 1) {
		fprintf(stderr, "failed reading orphan pid\n");
		close(hold[1]);
		return 0;
	}
	if (!check_one_own("orphan", orphan, 1)) {
		ok = 0;
	}
	kill(orphan, SIGKILL);
	close(hold[1]);
	return ok;
}

static int run_probe(
	int allow_mode, pid_t target_pid, pid_t target_ppid,
	const char *secret_arg, const char *secret_env
) {
	int fails = 0;

	/* 1. kern.procargs2 (command-line arguments and environment variables). */
	int mib_args[3] = {CTL_KERN, KERN_PROCARGS2, target_pid};
	char argbuf[65536];
	memset(argbuf, 0, sizeof(argbuf));
	size_t arglen = sizeof(argbuf);
	errno = 0;
	int r_args = sysctl(mib_args, 3, argbuf, &arglen, NULL, 0);
	int e_args = errno;
	int saw_arg = (r_args == 0) && contains_bytes(argbuf, arglen, secret_arg);
	int saw_env = (r_args == 0) && contains_bytes(argbuf, arglen, secret_env);
	if (allow_mode) {
		if (r_args != 0 || !saw_arg || !saw_env) {
			fprintf(stderr,
				"allow: kern.procargs2 r=%d e=%d saw_arg=%d saw_env=%d\n",
				r_args, e_args, saw_arg, saw_env);
			fails++;
		}
	} else if (r_args != -1 || e_args != EPERM || saw_arg || saw_env) {
		fprintf(stderr,
			"deny: kern.procargs2 r=%d e=%d saw_arg=%d saw_env=%d\n",
			r_args, e_args, saw_arg, saw_env);
		fails++;
	}

	/* 2. proc_pidpath (executable path). */
	char pathbuf[PROC_PIDPATHINFO_MAXSIZE];
	memset(pathbuf, 0, sizeof(pathbuf));
	errno = 0;
	int r_path = proc_pidpath(target_pid, pathbuf, sizeof(pathbuf));
	int e_path = errno;
	if (allow_mode) {
		if (r_path <= 0) {
			fprintf(stderr, "allow: proc_pidpath r=%d e=%d\n", r_path, e_path);
			fails++;
		}
	} else if (r_path != 0 || e_path != EPERM) {
		fprintf(stderr, "deny: proc_pidpath r=%d e=%d\n", r_path, e_path);
		fails++;
	}

	/* 3. proc_pidinfo(PROC_PIDTBSDINFO) (name, parent, start time). */
	struct proc_bsdinfo bsd;
	memset(&bsd, 0, sizeof(bsd));
	errno = 0;
	int r_bsd = proc_pidinfo(
		target_pid, PROC_PIDTBSDINFO, 0, &bsd, sizeof(bsd)
	);
	int e_bsd = errno;
	if (allow_mode) {
		if (r_bsd <= 0 || bsd.pbi_comm[0] == '\0' || bsd.pbi_ppid == 0 ||
			bsd.pbi_start_tvsec == 0) {
			fprintf(stderr, "allow: proc_pidinfo r=%d e=%d\n", r_bsd, e_bsd);
			fails++;
		}
	} else if (r_bsd != 0 || e_bsd != EPERM) {
		fprintf(stderr, "deny: proc_pidinfo r=%d e=%d comm=%s\n",
			r_bsd, e_bsd, bsd.pbi_comm);
		fails++;
	}

	/* 4. kern.proc.pid. */
	int mib_kp[4] = {CTL_KERN, KERN_PROC, KERN_PROC_PID, target_pid};
	struct kinfo_proc kp;
	size_t kplen = sizeof(kp);
	errno = 0;
	int r_kp = sysctl(mib_kp, 4, &kp, &kplen, NULL, 0);
	int e_kp = errno;
	if (allow_mode) {
		if (r_kp != 0 || kplen == 0) {
			fprintf(stderr, "allow: kern.proc.pid r=%d e=%d len=%zu\n",
				r_kp, e_kp, kplen);
			fails++;
		}
	} else if (r_kp != -1 || e_kp != EPERM) {
		fprintf(stderr, "deny: kern.proc.pid r=%d e=%d len=%zu\n",
			r_kp, e_kp, kplen);
		fails++;
	}

	/* 5. kern.proc.all (host process metadata table). */
	int mib_all[3] = {CTL_KERN, KERN_PROC, KERN_PROC_ALL};
	size_t alllen = 0;
	errno = 0;
	int r_all = sysctl(mib_all, 3, NULL, &alllen, NULL, 0);
	int e_all = errno;
	if (allow_mode) {
		if (r_all != 0 || alllen == 0) {
			fprintf(stderr, "allow: kern.proc.all r=%d e=%d len=%zu\n",
				r_all, e_all, alllen);
			fails++;
		}
	} else if (r_all != -1 || e_all != EPERM) {
		fprintf(stderr, "deny: kern.proc.all r=%d e=%d len=%zu\n",
			r_all, e_all, alllen);
		fails++;
	}

	/* 6. proc_listpids(PROC_ALL_PIDS). */
	int pids[8192];
	memset(pids, 0, sizeof(pids));
	errno = 0;
	int r_lall = proc_listpids(PROC_ALL_PIDS, 0, pids, sizeof(pids));
	int e_lall = errno;
	if (allow_mode) {
		if (!list_has_pid(pids, r_lall, target_pid)) {
			fprintf(stderr, "allow: proc_listpids(ALL) r=%d e=%d\n",
				r_lall, e_lall);
			fails++;
		}
	} else if (r_lall > 0 || e_lall != EPERM) {
		fprintf(stderr, "deny: proc_listpids(ALL) r=%d e=%d\n",
			r_lall, e_lall);
		fails++;
	}

	/* 7. proc_listpids(PROC_PPID_ONLY, target_ppid). */
	memset(pids, 0, sizeof(pids));
	errno = 0;
	int r_lppid = proc_listpids(
		PROC_PPID_ONLY, (uint32_t)target_ppid, pids, sizeof(pids)
	);
	int e_lppid = errno;
	if (allow_mode) {
		if (!list_has_pid(pids, r_lppid, target_pid)) {
			fprintf(stderr, "allow: proc_listpids(PPID) r=%d e=%d\n",
				r_lppid, e_lppid);
			fails++;
		}
	} else if (r_lppid > 0 || e_lppid != EPERM) {
		fprintf(stderr, "deny: proc_listpids(PPID) r=%d e=%d\n",
			r_lppid, e_lppid);
		fails++;
	}

	/* 8. csops(CS_OPS_IDENTITY) (code-signing identity / process name). */
	char csbuf[4096];
	memset(csbuf, 0, sizeof(csbuf));
	errno = 0;
	int r_cs = csops(target_pid, CS_OPS_IDENTITY, csbuf, sizeof(csbuf));
	int e_cs = errno;
	if (allow_mode) {
		if (r_cs != 0 || strnlen(csbuf + 8, sizeof(csbuf) - 8) == 0) {
			fprintf(stderr, "allow: csops r=%d e=%d\n", r_cs, e_cs);
			fails++;
		}
	} else if (r_cs != -1 || e_cs != EPERM) {
		fprintf(stderr, "deny: csops r=%d e=%d id=%s\n",
			r_cs, e_cs, csbuf + 8);
		fails++;
	}

	/* 9. kill(target_pid, 0) and (in deny mode) kill(target_pid, SIGTERM). */
	errno = 0;
	int r_k0 = kill(target_pid, 0);
	int e_k0 = errno;
	if (allow_mode) {
		if (r_k0 != 0) {
			fprintf(stderr, "allow: kill(0) r=%d e=%d\n", r_k0, e_k0);
			fails++;
		}
	} else {
		if (r_k0 != -1 || e_k0 != EPERM) {
			fprintf(stderr, "deny: kill(0) r=%d e=%d\n", r_k0, e_k0);
			fails++;
		}
		errno = 0;
		int r_kt = kill(target_pid, SIGTERM);
		int e_kt = errno;
		if (r_kt != -1 || e_kt != EPERM) {
			fprintf(stderr, "deny: kill(SIGTERM) r=%d e=%d\n", r_kt, e_kt);
			fails++;
		}
		if (!check_same_sandbox()) {
			fails++;
		}
	}

	return fails == 0 ? 0 : 1;
}

int main(int argc, char **argv) {
	if (argc < 2) {
		fprintf(stderr, "missing mode\n");
		return 2;
	}
	if (strcmp(argv[1], "hold") == 0) {
		if (argc < 4) {
			return 2;
		}
		char msg[64];
		snprintf(msg, sizeof(msg), "%d\n", (int)getpid());
		write_ready(argv[2], msg);
		wait_hold(argv[3]);
		return 0;
	}
	if (strcmp(argv[1], "hold-with-self") == 0) {
		if (argc < 4) {
			return 2;
		}
		if (!check_same_sandbox()) {
			return 1;
		}
		char msg[64];
		snprintf(msg, sizeof(msg), "%d %d\n", (int)getpid(), (int)getppid());
		write_ready(argv[2], msg);
		wait_hold(argv[3]);
		return 0;
	}
	if (strcmp(argv[1], "probe") == 0) {
		if (argc != 7) {
			return 2;
		}
		int allow_mode;
		if (strcmp(argv[2], "allow") == 0) {
			allow_mode = 1;
		} else if (strcmp(argv[2], "deny") == 0) {
			allow_mode = 0;
		} else {
			return 2;
		}
		return run_probe(
			allow_mode,
			(pid_t)atoi(argv[3]),
			(pid_t)atoi(argv[4]),
			argv[5],
			argv[6]
		);
	}
	fprintf(stderr, "unknown mode: %s\n", argv[1]);
	return 2;
}
