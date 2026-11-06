package api

import (
	"testing"

	"github.com/juthoff/Media-Player/server/internal/library"
)

// TestSubtitleTracksNeverOfferAnUnsupportedTrack holds subtitleTracks to the
// contract's three subtitle states at the conversion boundary: a track that
// carries an unsupportedReason is never also handed out with an id, whatever
// the stored row holds, so a client is never told a subtitle is both
// selectable and unshowable.
func TestSubtitleTracksNeverOfferAnUnsupportedTrack(t *testing.T) {
	name := "sb_stale"
	reason := "conversion failed"

	tests := []struct {
		// name describes the scenario.
		name string
		// embedded and sidecars are the stored tracks handed to the conversion.
		embedded []library.SubtitleTrack
		sidecars []library.SidecarSubtitle
	}{
		{
			name:     "an embedded track holding both a WebVTT name and a reason",
			embedded: []library.SubtitleTrack{{Index: 2, WebVTTName: &name, UnsupportedReason: &reason}},
		},
		{
			name: "a sidecar holding both a WebVTT name and a reason",
			sidecars: []library.SidecarSubtitle{{
				RelativePath: "Film.en.srt", Codec: "subrip",
				WebVTTName: &name, UnsupportedReason: &reason,
			}},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := subtitleTracks(tc.embedded, tc.sidecars)
			if len(got) != 1 {
				t.Fatalf("subtitleTracks returned %d tracks, want 1", len(got))
			}
			if got[0].Id != nil {
				t.Errorf("id = %q alongside unsupportedReason %q, want it omitted", *got[0].Id, reason)
			}
			if got[0].UnsupportedReason == nil || *got[0].UnsupportedReason != reason {
				t.Errorf("unsupportedReason = %v, want %q kept", got[0].UnsupportedReason, reason)
			}
		})
	}
}
