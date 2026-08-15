package media

// Info is what one probe learned about one file.
//
// The fields mirror the probe-derived half of library.MediaFile one for one,
// including the pointers, so the scanner copies them across by assignment
// rather than by conversion. A field added here has to be added there too;
// nothing in the compiler will say so.
//
// Nil means "the file reports nothing", not "not probed yet" — that distinction
// belongs to library.MediaFile.ProbedAt, which is the scanner's clock and
// deliberately absent from this type. After a Probe that returns no error,
// Container is the one pointer guaranteed non-nil.
type Info struct {
	// Container is the file format. For the MP4 family it is the file's own
	// extension, mp4 or m4v; for anything else it is what ffprobe called the
	// format, and Playable is false.
	Container *string
	// VideoCodec is the codec of the selected video stream, normally h264 or
	// hevc. Nil when the file carries no video stream, or carries only cover
	// art.
	VideoCodec *string
	// AudioCodec is the codec of the selected audio stream, normally aac. Nil
	// when the file carries no audio stream.
	AudioCodec *string
	// DurationSeconds is the runtime the container reports, falling back to the
	// video stream's own duration. Nil when neither reports a positive number.
	DurationSeconds *float64
	// Width is the frame width in pixels, as coded. A file rotated by a display
	// matrix still reports its coded orientation; nothing here reads the matrix.
	Width *int
	// Height is the frame height in pixels, as coded. It is set exactly when
	// Width is.
	Height *int
	// BitrateBps is the overall bitrate the container reports. Nil when it
	// reports none: this is not synthesised from size and duration, because the
	// contract makes the field nullable precisely so that a file with nothing to
	// say can say nothing.
	BitrateBps *int64
	// Faststart records whether the moov atom precedes the media data, which
	// decides whether playback can begin before the whole file is reachable. It
	// is recorded only — the mount is read-only and the file is never rewritten.
	// Nil for a non-MP4 file, and for an MP4 whose layout could not be read.
	Faststart *bool
	// Playable is whether this file can be direct-played. False is the safe
	// direction, so it stays false for every file this package could not fully
	// vouch for.
	Playable bool
	// PlayabilityReason says why, when Playable is false, in words a human can
	// act on. Nil when the file plays.
	//
	// The reason is persisted and served to clients, so it names only codec and
	// format identifiers drawn from ffprobe's own tables — never a filename and
	// never a value copied out of the file itself.
	PlayabilityReason *string
}
