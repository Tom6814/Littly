//go:build linux

package acp

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
)

// namespaceCommandRunner runs local commands in a private
// user/mount/network namespace. The workspace is the only writable persistent
// filesystem; host home, service secrets and network access are not present.
type namespaceCommandRunner struct {
	goRoot string
}

func newCommandRunner() commandRunner {
	goRoot := strings.TrimSpace(os.Getenv("GOROOT"))
	if goRoot == "" {
		goRootBytes, err := exec.Command("go", "env", "GOROOT").Output()
		if err == nil {
			goRoot = strings.TrimSpace(string(goRootBytes))
		}
	}
	return namespaceCommandRunner{goRoot: goRoot}
}

// ProbeNamespaceSandbox verifies whether this Linux environment permits the
// user/mount/network namespaces required by the executor. Some CI kernels or
// container runtimes forbid them even though the same binary works on a normal
// host; callers can use this to distinguish an unsupported environment from a
// sandbox regression.
func ProbeNamespaceSandbox(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "unshare", "-Umrn", "true")
	output, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("namespace sandbox unavailable: %w: %s", err, strings.TrimSpace(string(output)))
	}
	return nil
}

func (r namespaceCommandRunner) Run(ctx context.Context, dir string, argv []string) ([]byte, error) {
	args := []string{"-Umrn", "/bin/sh", "-c", namespaceSandboxScript, "littly-acp", dir, r.goRoot}
	args = append(args, argv...)
	cmd := exec.CommandContext(ctx, "unshare", args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			// Killing only the immediate shell can orphan the compiler/test
			// inside the namespace. The sandboxed command is always placed in
			// its own process group so timeout kills the whole workload.
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		case <-done:
		}
	}()
	err := cmd.Wait()
	close(done)
	output := append(stdout.Bytes(), stderr.Bytes()...)
	return output, err
}

// The command argv is passed positionally after the fixed script; it is never
// interpolated into shell text. Inside the namespace only the workspace is
// writable, system mounts are read-only, there is no host home directory, and
// the fresh network namespace has no external route.
const namespaceSandboxScript = `set -eu
workspace=$1
goroot=$2
shift 2
root=$(mktemp -d /tmp/littly-acp-root.XXXXXX)
cleanup() { umount -R "$root" 2>/dev/null || true; rm -rf "$root"; }
trap cleanup EXIT
mkdir -p "$root/workspace" "$root/usr" "$root/bin" "$root/lib" "$root/lib64" "$root/tmp" "$root/etc" "$root/dev"
mount --bind "$workspace" "$root/workspace"
mount --bind /usr "$root/usr"
mount -o remount,ro,bind "$root/usr" 2>/dev/null || true
mount --bind /bin "$root/bin" 2>/dev/null || true
mount -o remount,ro,bind "$root/bin" 2>/dev/null || true
mount --bind /lib "$root/lib" 2>/dev/null || true
mount -o remount,ro,bind "$root/lib" 2>/dev/null || true
if [ -d /lib64 ]; then
	mount --bind /lib64 "$root/lib64" 2>/dev/null || true
	mount -o remount,ro,bind "$root/lib64" 2>/dev/null || true
fi
if [ -n "$goroot" ] && [ -d "$goroot" ]; then
	mkdir -p "$root/opt/go"
	mount --bind "$goroot" "$root/opt/go"
	mount -o remount,ro,bind "$root/opt/go" 2>/dev/null || true
fi
for dev in null zero random urandom; do
	touch "$root/dev/$dev"
	mount --bind "/dev/$dev" "$root/dev/$dev" 2>/dev/null || true
done
printf 'root:x:0:0:root:/workspace:/bin/sh\nnobody:x:65534:65534:nobody:/workspace:/bin/sh\n' > "$root/etc/passwd"
printf 'root:x:0:\nnogroup:x:65534:\n' > "$root/etc/group"
mount -t tmpfs -o size=256m tmpfs "$root/tmp"
# The namespace removes host/network authority; these limits keep a runaway
# experiment from consuming the whole machine while still allowing real builds.
ulimit -t 120 -u 128 -n 256 -v 1048576 2>/dev/null || true
exec chroot "$root" /usr/bin/env -i -C /workspace PATH=/opt/go/bin:/usr/bin GOROOT=/opt/go GOTELEMETRY=off HOME=/workspace TMPDIR=/tmp GOCACHE=/tmp/go-cache "$@"
`
