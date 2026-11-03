package media

import (
	"context"
	"time"
)

// MaxSubtitleSidecarBytes is the largest subtitle sidecar CheckSubtitleSidecar
// accepts. A feature film's SubRip or WebVTT file is well under 200 KiB and a
// heavily styled .ass a few hundred more; 8 MiB is far past any real one and
// still bounds what the WebVTT conversion (#607) will ever be handed, which is
// the cap ADR 0019 asks for on a sidecar before it is converted. Exported so
// the scanner can refuse a file its walk already measured past the cap without
// opening it again on every scan.
const MaxSubtitleSidecarBytes = 8 << 20

// CheckSubtitleSidecar examines the subtitle file at relPath beneath rootPath —
// a .srt, .vtt or .ass beside a video — and returns its size and modification
// time as the descriptor it opened reports them (#606).
//
// Nothing is read. A scan records the file as one of its title's tracks from
// its name alone, and the size and time are the fingerprint that lets a rescan
// skip it and the conversion (#607) skip a file it has converted already. The
// open is still made, rather than trusting the walk's lstat: it is what proves
// the file is a regular file this process may open inside the root, through
// the same localName checks and openInRoot that ReadSidecar uses, so a
// symbolic link planted on the share is refused with ErrNotRegularFile exactly
// as a media file would be.
//
// Errors: ErrSidecarTooLarge for a file past MaxSubtitleSidecarBytes, a fact
// about its content; ErrNotRegularFile and the fs errors openInRoot returns for
// one that could not be opened; ctx.Err() for a cancelled caller; and a plain
// error for a root that is not absolute or a relPath that leaves it. None
// names the file, for the reason ReadSidecar's doc gives.
func CheckSubtitleSidecar(ctx context.Context, rootPath, relPath string) (int64, time.Time, error) {
	name, err := localName(ctx, rootPath, relPath)
	if err != nil {
		return 0, time.Time{}, err
	}

	file, info, err := openInRoot(rootPath, name)
	if err != nil {
		return 0, time.Time{}, err
	}
	// Closed unread: the open and its fstat are the whole check.
	defer file.Close()

	if info.Size() > MaxSubtitleSidecarBytes {
		return 0, time.Time{}, ErrSidecarTooLarge
	}
	return info.Size(), info.ModTime(), nil
}
