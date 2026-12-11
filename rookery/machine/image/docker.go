package image

// Profile is the common Docker configuration for local hosts and machines.
type Profile struct {
	CapAdd, SecurityOpt, Cmd []string
}

// DockerProfile keeps Docker's device allowlist at both levels. Nested
// runtimes need mounts, network setup and session keyrings. Never pass
// host devices or fall back to privileged mode. See machine_console and
// docker_local_console.
func DockerProfile() Profile {
	return Profile{
		CapAdd:      []string{"SYS_ADMIN", "NET_ADMIN"},
		SecurityOpt: []string{"apparmor=unconfined", "label=type:container_runtime_t", "seccomp=unconfined"},
		// PID 1 must be at the root of its own v2 hierarchy. Only the
		// network sysctls need to be writable for the nested bridge.
		Cmd: []string{"sh", "-ec", `grep -qx '0::/' /proc/self/cgroup
test ! -e /dev/tty0 && test ! -e /dev/tty1 && test ! -e /dev/dri || exit 1
mount -o remount,rw /sys/fs/cgroup
mount --bind /proc/sys/net /proc/sys/net
mount -o remount,bind,rw /proc/sys/net
exec /sbin/init --unit=multi-user.target`},
	}
}
