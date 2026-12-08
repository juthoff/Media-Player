package cachefile

import (
	"os"
	"syscall"
)

// ForeignOwner reports the uid owning a directory or file this server writes
// into, and whether that owner is somebody other than this process and root.
//
// It is the half of a permission check mode bits cannot answer. Narrowing the
// group and other bits never touches the owner's own, so a third, unprivileged
// owner keeps create-and-unlink whatever the mode: it can replace a cached file
// under its derivable name (#202, #708), list every capability name in a cache
// (#354), or plant the hot index journal a boot refuses to open beside (#138,
// #706). The shape is a /data bind-mounted from a host directory an ordinary
// host account owns, with this server running as root inside the container.
// Root and this process are the two owners whose write bit is no wider than
// this server's own: root can write anywhere regardless, and may provision the
// directory, and this process is the one being protected.
//
// sys is fs.FileInfo.Sys(), taken as such so the decision is a table and not a
// second uid. It fails closed: anything that is not a non-nil *syscall.Stat_t
// is foreign, because an owner that cannot be read is not an owner that is
// fine. On the platforms this builds for the assertion always holds for a real
// stat, so the closed branch costs nobody a boot or a cache. The uid returned
// with a failed assertion is zero and means nothing.
//
// What it costs is a refusal on hosts where the owner only looks foreign: an
// NFS export with root_squash, where root's mkdir comes back owned by the
// overflow uid, or a user-namespaced container showing a host uid as that same
// overflow uid. The add-on's own /data is root-owned and outside it.
func ForeignOwner(sys any) (uid uint32, foreign bool) {
	stat, ok := sys.(*syscall.Stat_t)
	if !ok || stat == nil {
		return 0, true
	}
	return stat.Uid, stat.Uid != 0 && int(stat.Uid) != os.Geteuid()
}
