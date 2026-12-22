package media

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strconv"
)

const (
	// PosterRecipe names the parameters of the cover ComposePoster makes, and
	// is what a caller folds into a derived image identifier, on
	// ThumbnailRecipe's terms: bump it when the cover this package composes
	// from the same poster would look different, and not for a flag that only
	// decides which posters yield one. A name of its own, so that a cover and
	// a frame never share an identifier even for one path, size and time.
	PosterRecipe = "poster-v1"

	// PortraitPosterRecipe names the parameters of the portrait picture
	// ComposePortraitPoster makes, on PosterRecipe's terms. A name of its own,
	// so that a poster's cover and its portrait never share an identifier.
	PortraitPosterRecipe = "poster-portrait-v1"

	// EmbeddedPortraitRecipe names the parameters of the portrait picture
	// ComposeEmbeddedPortrait makes of the cover art a video file carries, on
	// PosterRecipe's terms. A name of its own, so that the picture made of a
	// film's own file never shares an identifier with that film's frame.
	EmbeddedPortraitRecipe = "embedded-portrait-v1"

	// MaxPosterBytes is the largest poster file ComposePoster and
	// ComposePortraitPoster hand to ffmpeg.
	//
	// A poster is a few hundred kilobytes and a generous one a few megabytes;
	// sixteen mebibytes admits every real one and keeps a file that merely
	// carries a poster's name from being read across the network share in
	// full. It bounds the read, not the decode: -max_pixels and the memory
	// ceiling bound that, as they do for a frame. Untyped, so a caller can
	// compare it with a file size without a conversion.
	//
	// It is checked once, on the opened descriptor's size, before ffmpeg runs:
	// a poster that grows during the run can be read past it, an accepted risk
	// the package comment states (#88).
	MaxPosterBytes = 16 << 20

	// coverWidth is the width of a composed cover in pixels: thumbnailWidth,
	// so a cover and a frame fill a card alike.
	coverWidth = thumbnailWidth

	// coverHeight is the height of a composed cover in pixels: 16:9 of
	// coverWidth, the shape of every card (ADR 0036). Fixed, where a frame's
	// height follows its film, because a poster has no 16:9 shape to follow.
	coverHeight = 360

	// portraitWidth is the width of a portrait picture in pixels: enough for
	// a portrait card at twice its widest layout width, and three quarters of
	// a cover's, since a portrait card is the narrower of the two.
	portraitWidth = 480

	// portraitHeight is the height of a portrait picture in pixels: 2:3 of
	// portraitWidth, the shape of a portrait card and of most posters.
	portraitHeight = 720

	// dropColourProfile is the filter both poster graphs end with: it deletes
	// the ICC profile a decoder hands on as frame side data, which the MJPEG
	// encoder would otherwise write back out verbatim (posterArgs).
	dropColourProfile = "sidedata=mode=delete:type=ICC_PROFILE"

	// coverBlur is the box blur's radius, in pixels of the cover, applied to
	// the enlarged copy of the poster behind it: wide enough that the
	// background reads as colour and not as a second, cropped poster.
	coverBlur = 20

	// coverBlurPasses is how often that blur is applied. Two passes of a box
	// blur lose the box's hard edges, which one pass leaves visible at this
	// radius.
	coverBlurPasses = 2

	// stillImageDemuxers is the -format_whitelist of a poster run: the two
	// demuxers ffmpeg gives a JPEG and a PNG it recognises by content. They
	// are the names for a single still read from a descriptor; image2, the
	// demuxer for a numbered sequence of files, refuses one, and nothing that
	// can name a further file (a concat script, a playlist) is among them.
	stillImageDemuxers = "jpeg_pipe,png_pipe"

	// stillImageDecoders is the -codec_whitelist of a poster run: the decoders
	// for those two formats and no other, so a file one of the demuxers
	// accepts cannot route its payload to a decoder this package never meant
	// to expose to a poster.
	stillImageDecoders = "mjpeg,png"
)

// ErrPosterTooLarge reports that a poster file is larger than MaxPosterBytes.
// Nothing was run for it. It costs the season its cover and nothing more.
var ErrPosterTooLarge = errors.New("media: the poster file exceeded the size limit")

// ErrPosterUnavailable reports that this Thumbnailer composes no posters:
// NewThumbnailer's poster self-check found its ffmpeg cannot run a poster's
// filter graph, and said so once (#87). Nothing was run and nothing was read.
// It is a fact about the deployment rather than the poster, so a caller keeps
// whatever picture it already has rather than dropping it.
var ErrPosterUnavailable = errors.New("media: this ffmpeg cannot compose posters")

// ComposesPosters reports whether ComposePoster, ComposePortraitPoster and
// ComposeEmbeddedPortrait run ffmpeg at all. False only where NewThumbnailer's poster self-check failed;
// they then return ErrPosterUnavailable without running anything (#87).
func (t *Thumbnailer) ComposesPosters() bool { return !t.postersUnavailable }

// ComposePoster decodes the still image at relPath under rootPath, a season's
// poster, and returns a 16:9 cover as JPEG bytes: the whole poster, scaled to
// fit and centred, over a blurred, enlarged copy of itself (ADR 0043).
//
// The file is named and opened the way Extract's is, and for the same reasons:
// rootPath is the library root's absolute mount point, relPath the
// slash-relative path beneath it, and what ffmpeg is handed is the descriptor
// this package opened inside that root, never a path. A poster is untrusted
// input on a sidecar's terms (ADR 0016) — anyone who can write to the share can
// write one — so it is decoded by the same unprivileged, memory-bounded child a
// frame is, under an allow list that admits a JPEG or a PNG and nothing else.
// What comes back was encoded here; the poster's own bytes go no further.
//
// Nothing is written to disk here, as in Extract: where the cover ends up is
// the caller's decision.
//
// An error means there is no cover for this poster, which costs the season its
// cover and nothing else. It is one of:
//
//   - ErrPosterTooLarge, when the file is larger than MaxPosterBytes; nothing
//     was run
//   - *ExtractError, matched with errors.As, when ffmpeg ran and refused the
//     file — one that is neither a JPEG nor a PNG, whatever it is named
//   - ErrNoFrame, when ffmpeg exited cleanly without writing a JPEG
//   - ErrNotRegularFile, when something other than a regular file stands where
//     the walk saw the poster, on Extract's terms
//   - ErrExtractTooLarge, when ffmpeg wrote more than the cap allows
//   - ErrExtractInterrupted, when a signal killed it before it could exit
//   - ErrExtractMemoryLimitFailed, when the memory-limit trampoline could not
//     apply its ceiling or start ffmpeg
//   - an fs error, matching fs.ErrNotExist or fs.ErrPermission, when the file
//     could not be opened
//   - context.DeadlineExceeded when the run outlived the timeout, or
//     context.Canceled when the caller cancelled it
//   - a plain error for a root that is not absolute, a stored path that leaves
//     it, or an ffmpeg that could not start
//   - ErrPosterUnavailable, when NewThumbnailer found this ffmpeg cannot run a
//     poster graph at all; nothing was run or opened
//
// No error it returns names the file, on the rule the package comment states.
//
// NewThumbnailer proves this argv once, against a staged picture, alongside the
// frame argv (verifyPosterArgv). An ffmpeg built without a filter or decoder
// posterArgs names is warned about there, once, and every composition after
// it returns ErrPosterUnavailable rather than failing one poster at a time,
// every scan (#87).
func (t *Thumbnailer) ComposePoster(ctx context.Context, rootPath, relPath string) ([]byte, error) {
	return t.composePoster(ctx, rootPath, relPath, MaxPosterBytes, posterArgs)
}

// ComposePortraitPoster decodes the still image at relPath under rootPath, a
// season's or a series' poster, and returns a 2:3 portrait picture of it as
// JPEG bytes: the poster cropped to its largest centred 2:3 region and scaled
// to portraitWidth by portraitHeight, with nothing added around it (ADR 0046).
//
// It is ComposePoster with another filter graph, for a card that is itself
// portrait: the file is named, opened, bounded and decoded on the same terms,
// and every error is one of ComposePoster's, meaning the same.
func (t *Thumbnailer) ComposePortraitPoster(ctx context.Context, rootPath, relPath string) ([]byte, error) {
	return t.composePoster(ctx, rootPath, relPath, MaxPosterBytes, portraitPosterArgs)
}

// ComposeEmbeddedPortrait decodes the cover art the video file at relPath
// under rootPath carries, and returns the 2:3 portrait picture
// ComposePortraitPoster would make of it as JPEG bytes (#111, ADR 0047).
// streamIndex is Info.CoverStreamIndex as the probe recorded it: the absolute
// index of the attached picture, an MP4 or M4V covr atom.
//
// It is ComposePortraitPoster over another kind of file. The file is named,
// opened and handed over as a descriptor on the same terms, and decoded by the
// same unprivileged, memory-bounded child under the same timeout and output
// cap. Three things differ:
//
//   - MaxPosterBytes is not applied. The file is the film, and ffmpeg reads
//     its index and the one packet -map names, not the film.
//   - The demuxer allow list is the MP4 family's, as Extract's is, so a file
//     of any other container is refused whatever the probe recorded for it.
//   - A negative streamIndex is refused before anything is opened or run, on
//     Extract's rule for a number that has been through a database.
//
// The decoder allow list stays a poster's, a JPEG or a PNG. That is what makes
// streamIndex safe to take from a stored row: an index that names the feature,
// an audio track or no stream at all is refused by ffmpeg and costs the film
// its portrait, and never decodes anything a poster could not.
//
// Every error is one of ComposePoster's, meaning the same, but for
// ErrPosterTooLarge, which this never returns, and the plain error for a
// negative index. ErrPosterUnavailable is among them: this runs the portrait's
// filter graph, so a Thumbnailer whose poster self-check failed composes no
// embedded portrait either. No error names the file.
func (t *Thumbnailer) ComposeEmbeddedPortrait(
	ctx context.Context,
	rootPath, relPath string,
	streamIndex int,
) ([]byte, error) {
	if streamIndex < 0 {
		return nil, errors.New("media: a non-negative cover stream index is required")
	}
	return t.composePoster(ctx, rootPath, relPath, noSizeLimit,
		func(operand string) []string { return embeddedPortraitArgs(streamIndex, operand) })
}

// noSizeLimit is the sizeLimit composePoster takes for a file it is to hand
// to ffmpeg whatever its size: a video, of which only the cover is read.
const noSizeLimit = 0

// composePoster is the body ComposePoster, ComposePortraitPoster and
// ComposeEmbeddedPortrait share: it opens the file inside its root, refuses
// one over sizeLimit bytes unless that is noSizeLimit, runs ffmpeg with the
// argv args builds for the opened descriptor and returns the JPEG it wrote.
// args is posterArgs, portraitPosterArgs or a closure over
// embeddedPortraitArgs: with sizeLimit, all in which the pictures differ.
func (t *Thumbnailer) composePoster(
	ctx context.Context,
	rootPath, relPath string,
	sizeLimit int64,
	args func(operand string) []string,
) ([]byte, error) {
	if t.postersUnavailable {
		return nil, ErrPosterUnavailable
	}
	name, err := storedName(rootPath, relPath)
	if err != nil {
		return nil, err
	}
	// Only for the diagnostic logged below; ffmpeg is handed the descriptor.
	path := filepath.Join(rootPath, name)

	ctx, cancel := context.WithTimeout(ctx, t.timeout)
	defer cancel()

	file, info, err := openInRoot(rootPath, name)
	if err != nil {
		return nil, err
	}
	defer file.Close()

	// The descriptor's own size, so the cap is on the file ffmpeg will read
	// and not on whatever the name pointed at when the walk saw it.
	if sizeLimit != noSizeLimit && info.Size() > sizeLimit {
		return nil, ErrPosterTooLarge
	}

	stdout, stderr, runErr := runFFmpeg(ctx, t.binary, t.trampoline, t.runAs, t.logger, file, maxImage, args)

	// The terminus for ffmpeg's diagnostics, as in Extract: first line only,
	// logged here and handed no further.
	if diagnostics := firstLine(stderr.String()); diagnostics != "" {
		t.logger.WarnContext(ctx, "ffmpeg reported a problem with a poster", "path", path, "output", diagnostics)
	}

	if runErr != nil {
		return nil, ffmpegExit(runErr, t.trampoline)
	}
	if stdout.overflow {
		return nil, ErrExtractTooLarge
	}
	// A clean exit is not proof of an image, as in Extract: the output is
	// checked for the JPEG start-of-image marker, so nothing that is not one
	// is cached under an identifier that says the cover is done.
	image := stdout.Bytes()
	if !bytes.HasPrefix(image, jpegMagic) {
		return nil, ErrNoFrame
	}
	return bytes.Clone(image), nil
}

// posterArgs builds the argv every cover composition runs, through
// composeArgs, which portraitPosterArgs shares: what is said here of the
// options around the graph holds for both. Like
// thumbnailArgs it names no file: -i takes operand, the /dev/fd/N value for
// the file the caller has already opened, as attachDescriptor derived it.
//
// The whitelists and bounds stand before -i and must stay there, for the
// reason thumbnailArgs gives: they are input options, and past -i they would
// configure the output and leave the input on libavformat's defaults, which is
// every demuxer and every protocol. The bounds are a frame's own —
// maxDecodePixels, maxDecodeAlloc, one thread each for the decoder and the
// filter graph (-filter_complex_threads, since -filter_threads sizes only a
// simple -vf graph) — because a poster is decoded on the same machine beside the
// same stream being served.
//
// The filter graph is the composition, and changing how it looks means
// bumping PosterRecipe. The poster is split in two. One copy is cropped to
// its own largest 16:9 centre, scaled to the cover and blurred: the
// background. Cropped before it is scaled, never after: scaling a poster of an
// extreme shape until it covers the cover would build a frame far larger than
// the poster itself — a few hundred megabytes for a strip -max_pixels admits —
// and -max_pixels bounds the decoder, not a filter. This way no frame in the
// graph is larger than the poster or the cover. The other copy is scaled until
// it fits inside the cover, to even dimensions because the yuvj420p pinned
// below is 4:2:0, and laid over the background's centre. So the whole poster
// shows, whatever its shape, and no bar is left beside it.
//
// The graph ends by dropping the poster's colour profile. A decoder hands an
// embedded ICC profile on as frame side data, the filters carry it, and the
// MJPEG encoder writes it back out verbatim: bytes the poster's writer chose,
// in a file getImage serves without a credential. Without it, what is served
// is pixels this server encoded and nothing else (ADR 0043).
//
// -frames:v 1 takes one picture; the output is "-", standard output, with the
// muxer, encoder, pixel format and quality a frame is written with.
func posterArgs(operand string) []string {
	size := strconv.Itoa(coverWidth) + ":" + strconv.Itoa(coverHeight)
	graph := "split[fill][whole];" +
		"[fill]crop=w='min(iw,ih*16/9)':h='min(ih,iw*9/16)':exact=1," +
		"scale=" + size + "," +
		"boxblur=" + strconv.Itoa(coverBlur) + ":" + strconv.Itoa(coverBlurPasses) + "[background];" +
		"[whole]scale=" + size + ":force_original_aspect_ratio=decrease:force_divisible_by=2[poster];" +
		"[background][poster]overlay=(W-w)/2:(H-h)/2," +
		dropColourProfile
	return composeArgs(composeInput{demuxers: stillImageDemuxers}, operand, "-filter_complex", graph)
}

// portraitPosterArgs builds the argv every portrait composition runs: the one
// posterArgs builds, with the portrait's filter graph in place of the cover's.
//
// The graph crops the poster to its largest centred 2:3 region and scales that
// to the portrait's size. Cropped before it is scaled, for posterArgs' reason:
// no frame in the graph is then larger than the poster or the picture made of
// it. Neither side of the crop falls below one pixel, a guard the cover's
// graph lacks: a poster a pixel wide is refused there, and a scan does not
// ask for the portrait of a poster whose cover was refused. A poster of the usual shape loses nothing or a sliver; a
// wide one loses its sides, since a portrait card shows no bars. Changing how
// it looks means bumping PortraitPosterRecipe. It ends by dropping the colour
// profile, as the cover's does.
func portraitPosterArgs(operand string) []string {
	return composeArgs(composeInput{demuxers: stillImageDemuxers}, operand, "-vf", portraitFilterGraph())
}

// portraitFilterGraph returns the filter graph of a portrait picture, which
// portraitPosterArgs explains and embeddedPortraitArgs shares.
func portraitFilterGraph() string {
	return "crop=w='max(1,min(iw,ih*2/3))':h='max(1,min(ih,iw*3/2))':exact=1," +
		"scale=" + strconv.Itoa(portraitWidth) + ":" + strconv.Itoa(portraitHeight) + "," +
		dropColourProfile
}

// embeddedPortraitArgs builds the argv every embedded-portrait composition
// runs: the one portraitPosterArgs builds, graph and bounds alike, over a
// video file in place of a still. streamIndex is the attached picture's
// absolute ffprobe index.
//
// Three things differ from a poster's argv, all in what is read:
//
//   - -format_whitelist is mp4FamilyDemuxers, thumbnailArgs' value and for its
//     reason: the file is a video this server indexes, and nothing else is
//     demuxed.
//   - -map names the stream by its absolute index, as thumbnailArgs' does, in
//     place of the first-video-stream rule ffmpeg would otherwise apply, which
//     picks the feature.
//   - -nofind_stream_info skips libavformat's stream analysis. That pass opens
//     a decoder for every stream of the file, mapped or not, and the decoder
//     allow list refuses the feature's and the audio's: the run still
//     succeeds, but with an error line on stderr for each, which would be
//     logged as a problem for every film. An MP4's index already names each
//     stream's codec, and the cover's size comes from its own decode, so
//     nothing the run needs is lost, and no decoder but the cover's is opened.
//
// -codec_whitelist stays stillImageDecoders. It is what bounds streamIndex: a
// number that names anything but a JPEG or a PNG picture is refused when its
// decoder is opened.
func embeddedPortraitArgs(streamIndex int, operand string) []string {
	input := composeInput{
		demuxers:       mp4FamilyDemuxers,
		skipStreamInfo: true,
		stream:         &streamIndex,
	}
	return composeArgs(input, operand, "-vf", portraitFilterGraph())
}

// composeInput is what a composition's argv says about the file it reads, the
// part in which a poster file and a video carrying a cover differ.
type composeInput struct {
	// demuxers is the -format_whitelist value.
	demuxers string
	// skipStreamInfo adds -nofind_stream_info, for embeddedPortraitArgs'
	// reason.
	skipStreamInfo bool
	// stream is the absolute index -map names. Nil for a still, which has one
	// stream and takes no -map.
	stream *int
}

// composeArgs is the argv a composition shares, whichever picture it makes
// and of whichever file: input says how the file is read, graphFlag is
// -filter_complex or -vf and graph the filter graph it takes. The order is
// posterArgs' to explain.
func composeArgs(input composeInput, operand, graphFlag, graph string) []string {
	argv := []string{
		"-hide_banner",
		"-v", "error",
		"-nostdin",
		"-filter_threads", "1",
		// -filter_threads sizes a simple graph (-vf) only; a -filter_complex
		// graph takes its thread count from this flag, whose default is one
		// thread per core.
		"-filter_complex_threads", "1",
		"-protocol_whitelist", "file",
		"-format_whitelist", input.demuxers,
		"-codec_whitelist", stillImageDecoders,
		"-threads", "1",
		"-max_pixels", strconv.Itoa(maxDecodePixels),
		"-max_alloc", strconv.Itoa(maxDecodeAlloc),
	}
	// An input option like the ones above, so it too stands before -i.
	if input.skipStreamInfo {
		argv = append(argv, "-nofind_stream_info")
	}
	argv = append(argv, "-i", operand)
	if input.stream != nil {
		argv = append(argv, "-map", "0:"+strconv.Itoa(*input.stream))
	}
	return append(argv,
		"-frames:v", "1",
		graphFlag, graph,
		"-f", "image2",
		"-c:v", "mjpeg",
		"-pix_fmt", "yuvj420p",
		"-q:v", strconv.Itoa(thumbnailQuality),
		"-",
	)
}
