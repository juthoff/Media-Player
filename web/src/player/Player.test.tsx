/**
 * Tests for `Player`, the component that hands a signed stream URL to a
 * `<video>` element and shows the title beside it.
 *
 * Scenarios and the attributes each one checks:
 * 1. The video gets the stream URL and the playback attributes, and no native
 *    controls since the overlay replaces them (#1308): the number of
 *    `<video>` elements, its `src` attribute, the absence of `controls`, and
 *    the `playsinline` and `preload` attributes.
 * 2. The title is rendered as literal text: the container's `textContent`
 *    holds the markup verbatim and no `<b>` element exists.
 * 3. The stream URL is written nowhere else: `localStorage.length`,
 *    `sessionStorage.length`, and the arguments of every call to
 *    `console.log`, `info`, `warn`, `error` and `debug`.
 * 4. A media error reports where playback stopped: the number of calls to
 *    `onError` and its argument, the video's `currentTime`.
 * 5. Loaded metadata on a renewed URL seeks and resumes: the video's
 *    `currentTime`, the number of calls to `play` and the `currentTime` it saw,
 *    and the number of calls to `onLoaded`, made after `play`.
 * 6. The first loaded metadata without resume plays at once but does not seek
 *    (#53): `currentTime` (still 0), the number of calls to `play` (one), and
 *    the number of calls to `onLoaded`, made after `play`.
 * 7. A refused `play()` is swallowed quietly: the number of calls to `play`,
 *    `onLoaded`, and every `console` method (Vitest fails the run on an
 *    unhandled rejection, so a leaked rejection fails this test too).
 * 8. A media error reports the element's error code and that it was playing:
 *    the number of calls to `onError` and its arguments, for an element whose
 *    `error.code` is 2 and which is not paused.
 * 9. Without `subtitles` there is no menu and no track: the number of
 *    `<select>` and `<track>` elements.
 * 10. With `subtitles` the menu follows the video, in the opened panel: the
 *     combobox named `Subtitles`, its `value`, and that it comes after the
 *     `<video>` in document order.
 * 11. A loaded subtitle is the video's one `<track>`: the number of `<track>`
 *     elements inside the `<video>`, and its `kind`, `src`, `default`,
 *     `srclang` and `label` attributes.
 * 12. A track without a language omits `srclang`: the presence of `srclang`
 *     and the `label` attribute.
 * 13. A selection whose file has not arrived yet has a menu but no `<track>`:
 *     the combobox named `Subtitles` and the number of `<track>` elements
 *     while `src` is null.
 * 14. A failed subtitle says so without opening the panel: the text of one of
 *     the `status` roles.
 * 15. The menu reports a choice: `onSelect`'s call count and argument.
 * 16. A mounted `<track>` is switched on: its `TextTrack`'s `mode` is
 *     `showing` after mount, and again after a new `src` remounts it.
 * 17. A `<track>` with no `TextTrack` (`null` or absent, as in jsdom) still
 *     renders: the number of `<track>` elements and its `src`, with no throw.
 * 18. A track whose language is an empty string omits `srclang`: the presence
 *     of `srclang` and the `label` attribute.
 * 19. Without `audio` there is no Audio menu, even once metadata loads with a
 *     browser track list: the combobox named `Audio` is absent.
 * 20. With `audio`, no Audio menu before `loadedmetadata`: the combobox named
 *     `Audio` is absent and no `enabled` flag has moved.
 * 21. After `loadedmetadata` with a browser list as long as `tracks`, the menu
 *     shows the choice and the browser plays it: the combobox named `Audio`,
 *     its `value`, and each list entry's `enabled`.
 * 22. A browser without `audioTracks` gets no menu and no throw: the combobox
 *     named `Audio` is absent after `loadedmetadata`.
 * 23. A browser list whose length differs from `tracks` is left alone: the
 *     combobox named `Audio` is absent and each entry's `enabled` unchanged.
 * 24. A new `selected` moves the browser's enabled track: each entry's
 *     `enabled` and the Audio combobox's `value` after a rerender.
 * 25. A new stream URL's rebuilt list gets the choice once its metadata
 *     loads: each entry of the fresh list's `enabled`.
 * 26. The menu reports a choice: `onSelect`'s call count and argument.
 * 27. A track switched in Safari's native picker is reported as the choice:
 *     `onSelect`'s call count and argument after the list's `change` event;
 *     a `change` that leaves the chosen track playing reports nothing, and
 *     none is reported after unmount.
 * 28. A browser list that stops lining up after load hides the menu: the
 *     combobox named `Audio` after a rerender whose `tracks` has another
 *     length.
 * 29. Removing `audio` after load hides the menu, and giving it back does not
 *     show it again before the next `loadedmetadata`: the combobox named
 *     `Audio` after each rerender, and after a fresh `loadedmetadata`.
 * 30. `selected` null after load (every track unplayable) still shows the
 *     menu and switches nothing: the combobox named `Audio`, its `value` (""),
 *     and each entry's `enabled`.
 * 31. A native `change` that leaves no track enabled reports nothing:
 *     `onSelect`'s call count.
 *
 * The track menus live in the overlay's `Audio & subtitles` panel (#1308), so
 * every menu lookup above opens the panel first when its button is shown.
 *
 * The overlay (#1308, ADR 0036):
 * 32. The player is one root holding the video and the overlay, headed by the
 *     title and leading home without a context: `div.player`, that it holds
 *     the `<video>` and `.player-overlay`, the level-2 heading's text, and the
 *     `href` of the link named `Back`.
 * 33. A context heads the overlay and sets the back route: the heading's
 *     text for an episode context and the `Back` link's `href`.
 * 34. The overlay follows the media events: the button named `Play` or
 *     `Pause` after `play` and `pause`; `.player-overlay__elapsed` after
 *     `timeupdate`; the Seek slider's `max` and `.player-overlay__remaining`
 *     after `durationchange` and `loadedmetadata` (and `0` for jsdom's NaN
 *     duration); the Volume slider's `aria-valuetext` and the button named
 *     `Mute` or `Unmute` after `volumechange`.
 * 35. The play button plays a paused video and pauses a playing one: the
 *     number of calls to `play` and `pause`.
 * 36. The skip buttons move ten seconds, within the film: the video's
 *     `currentTime` after `Forward 10 seconds` and `Back 10 seconds`, and at
 *     both ends.
 * 37. The Seek slider seeks: the video's `currentTime` after a change.
 * 38. The Volume slider sets the level and unmutes: the video's `volume` and
 *     `muted` after a change to a level above zero.
 * 39. The mute button toggles `muted`: the video's `muted` after each press.
 * 40. Full screen puts the document element in it (#57), so it outlasts the
 *     route change, and leaves through `document.exitFullscreen`: the number
 *     of calls and the element called on (`document.documentElement`), and
 *     the button's name after each `fullscreenchange`.
 * 41. Where only the video can go full screen (iPhone) the button hands over
 *     to Safari's own player: the number of calls to `webkitEnterFullscreen`
 *     and the element called on.
 * 42. With no full screen at all there is no button: the buttons named
 *     `Full screen` and `Exit full screen`.
 * 43. Shortcuts drive playback: per key on the page, the number of calls to
 *     `play` and `pause`, the video's `currentTime`, `volume` (clamped to
 *     0..1) and `muted`, the number of calls to `requestFullscreen`, and the
 *     `fireEvent` return value (false: default prevented).
 * 44. C turns subtitles off and back on to the last choice, else the first
 *     selectable track, and announces it: `onSelect`'s calls and argument and
 *     the announcer's text.
 * 45. C does nothing without subtitles or without a selectable track:
 *     `onSelect`'s call count, no throw.
 * 46. Escape closes the panel first, then leaves full screen, then goes back:
 *     the group named `Audio & subtitles`, the number of calls to
 *     `exitFullscreen`, and `location.hash`.
 * 47. Shortcuts stay out of form fields and native activation: with the
 *     target an input, a select or a textarea, the video's `currentTime` and
 *     `play` calls and the `fireEvent` return value; Escape from an input
 *     still goes back; Space on a button plays nothing while another shortcut
 *     on a button still works, and Space on a link toggles play (its
 *     `fireEvent` return value and `play` calls); modifiers and other keys are
 *     left alone.
 * 48. The controls hide three seconds after playback starts and come back on
 *     input: the overlay's `player-overlay--hidden` class and the root's
 *     `player--idle` class at 2999 and 3000 ms, after `pointermove`,
 *     `pointerdown` and a keydown; and never while paused or with the panel
 *     open.
 * 49. One persistent, visually hidden status announces each action: the
 *     number of `status` roles in the player before any action, its class,
 *     and its text after play, pause, mute, unmute and a volume step.
 * 50. The panel exists exactly when there is something in it: the button
 *     named `Audio & subtitles` with subtitle tracks, without any, with an
 *     empty track list, with an aligned two-track audio list, and with an
 *     aligned one-track list; the Audio combobox inside the opened group.
 *
 * Playback samples for progress recording (#1309), on fake timers, after
 * `loadedmetadata` with a duration of 5400 s; each sample is asserted whole
 * (`reason`, `positionSeconds`, `durationSeconds`):
 * 51. While playing, a sample every ten seconds: `onSample`'s calls at 9999 ms
 *     (none), at 10 000 ms and at 20 000 ms, each with the position then.
 * 52. No interval samples while paused: `onSample`'s calls after 30 s without
 *     `play`, and after a `pause` (only the `pause` sample) and 30 s more.
 * 53. The interval restarts on `play`: after 6 s of playback, a pause and a
 *     new `play`, `onSample`'s calls at 9999 ms and 10 000 ms after it.
 * 54. `pause`, `seeked` and `ended` each emit one sample of that reason, and
 *     `ended` stops the interval: `onSample`'s calls after each event and 30 s
 *     after `ended`.
 * 55. Leaving the page emits `hidden`: `onSample`'s calls after a
 *     `visibilitychange` with `document.visibilityState` `hidden`, none for
 *     `visible`, and one after `pagehide` on `window`.
 * 56. Unmounting emits `unmount` once and leaves no timer: `onSample`'s calls
 *     after unmounting mid-playback and 30 s later, and `vi.getTimerCount()`.
 * 57. Nothing is emitted before metadata loads: `onSample`'s call count after
 *     `play`, `pause`, `seeked`, `ended`, `hidden`, `pagehide`, 30 s and
 *     unmounting, with jsdom's unknown duration and no `loadedmetadata`.
 * 58. Without `onSample`, the same events and an unmount neither throw nor
 *     leave a timer: `vi.getTimerCount()` after unmounting.
 *
 * The next episode (#1310, ADR 0036), on fake timers with
 * `document.visibilityState` `visible`, for a video of 5400 s unless said:
 * 59. The overlay links to the next episode only when there is one: the
 *     `href` of the link named `Next episode` with `next`, its absence
 *     without.
 * 60. The card (region `Up next`) appears 20 s from the end, once metadata has
 *     loaded: the region after `timeupdate` at 21 s and at 20 s remaining,
 *     and before `loadedmetadata` at 10 s remaining.
 * 61. A video of 20 s or less gets the card only at `ended`: the region for a
 *     20 s video at 0.5 s remaining and after `ended`; and for a 21 s video at
 *     20 s remaining (present).
 * 62. A long video gets the card at `ended` too, and none ever appears
 *     without `next`: the region after `ended`, and after a near-end
 *     `timeupdate` and `ended` with no `next`.
 * 63. The card counts while playing or ended, not while paused: the number in
 *     `Playing in {n}` after 5 s paused, 1 s after `play`, and 1 s after
 *     `ended`.
 * 64. The countdown's end hands over: the `ended` samples `onSample` received
 *     (one, at the video's position), the `location.hash` seen during that
 *     sample (not yet the next episode's), and `location.hash` after
 *     (`next.href`).
 * 65. `Play now` hands over the same way: the `ended` samples, and
 *     `location.hash` after the click.
 * 66. Dismissing the card keeps it away for this title: the region after
 *     `Watch credits`, after a later `timeupdate`, after `ended` and 15 s
 *     more, `location.hash` (unchanged), and the link named `Next episode`
 *     (still there).
 * 67. The card's appearance is announced once: the announcer's text
 *     (`Next episode in 10 seconds.`) when it appears, and after a later
 *     `timeupdate`.
 * 68. A seek after the end decides by the element's `ended`: still at the end
 *     the card keeps counting (the number in `Playing in {n}` 1 s later); back
 *     in the film it goes away and hands nothing over (the region, and
 *     `location.hash` 15 s later).
 *
 * Edge paths:
 * 69. Escape without a context goes home, the default heading's Back route:
 *     `location.hash` (`#/`) and the `fireEvent` return value.
 * 70. A held key repeats seeking but not a toggle: for a `keydown` with
 *     `repeat` set, the number of calls to `play` after Space and the video's
 *     `currentTime` after ArrowRight, and both `fireEvent` return values.
 * 71. ArrowUp on a muted video starts from silence and unmutes: the video's
 *     `volume` and `muted`, and the announcer's text.
 * 72. The buffered bar ends where the range holding the position ends, else
 *     where the last range does: the `width` of `.player-overlay__buffered`
 *     for a position inside the first and the second of three ranges, and for
 *     one between ranges.
 * 73. Space on any focused element but a button toggles play: the number of
 *     calls to `play` and the `fireEvent` return value for a focusable `div`.
 *
 * Escape and the Up next card (#1324), in the next-episode setup above:
 * 74. Escape dismisses a showing card the way its own button does, stopping
 *     the countdown, and stays: the region after Escape, after a later
 *     `timeupdate` and 15 s more, the `ended` samples (none), `location.hash`
 *     (unchanged), the `fireEvent` return value, and the link named
 *     `Next episode` (still there).
 * 75. With the panel open and the card due, Escape closes only the panel,
 *     which brings the hidden card back, and a second one dismisses it: the
 *     region while the panel is open, the group named `Audio & subtitles` and
 *     the region after each Escape, and `location.hash`.
 * 76. One Escape peels one layer, panel, card, full screen, then the player:
 *     after each of four Escapes, the group, the region, the number of calls
 *     to `exitFullscreen`, and `location.hash`.
 *
 * The Up next card and the open panel (#1336), in the next-episode setup
 * above:
 * 77. The card yields to the open panel, whether it was showing first or
 *     comes due while the panel is open: the region (absent) and the hidden
 *     region's `hidden` attribute with the panel open, and the announcer's
 *     text when it comes due under the panel.
 * 78. The countdown runs on under the panel and hands over on time: the
 *     number in the hidden card's `Playing in {n}` after 4 s, and the `ended`
 *     samples and `location.hash` once its ten seconds are up.
 * 79. Closing the panel brings the card back where its countdown is: the
 *     region, its `hidden` attribute and the number in `Playing in {n}` after
 *     the panel button closes the panel.
 *
 * The overlay's Next episode and the Up next window (#1335), in the
 * next-episode setup above:
 * 80. Inside the window the link hands over as `Play now` does, navigating
 *     once: the link's `href` (`next.href`), the `fireEvent` return value
 *     (false: the link's own navigation is prevented), the `ended` samples
 *     (one, at the position) and `location.hash` after the click.
 * 81. Outside the window it records nothing and replaces the player's history
 *     entry with the next episode's, so Back from it does not return to this
 *     one: the link's `href`, the `fireEvent` return value (false: the
 *     player navigates, not the link), the `ended` samples (none),
 *     `location.hash` after the click (`next.href`) and `history.length`
 *     (unchanged).
 * 82. The window is the card's due window whether or not the card shows: with
 *     the card dismissed and with it hidden under the open panel, the
 *     `fireEvent` return value and the `ended` samples after the click.
 *
 * A click or tap on the video (#1327, ADR 0036), on fake timers; the input
 * type is the `pointerType` of the `pointerdown` before the click:
 * 83. A mouse click toggles play: the number of calls to `play` and `pause`
 *     and the announcer's text after a click while paused and one while
 *     playing.
 * 84. A click with no `pointerdown` before it counts as a mouse click, and a
 *     touch `pointerdown` is used up by its own click: the number of calls to
 *     `play` after a bare click, and after a touch tap followed by a bare
 *     click.
 * 85. A touch tap on hidden controls shows them without toggling play, and
 *     they hide again after the delay: `player-overlay--hidden` right after
 *     the tap and at 2999 and 3000 ms after it, and the calls to `play` and
 *     `pause`.
 * 86. A touch or pen tap on shown controls hides them without toggling play:
 *     `player-overlay--hidden` after each tap, and the calls to `play` and
 *     `pause`.
 * 87. While paused a touch tap neither plays nor hides the controls, which
 *     stay as they always do while paused: `player-overlay--hidden` and the
 *     calls to `play`.
 * 88. Clicks on the overlay act as the control hit and nothing more, and a
 *     touch tap on a bar's empty part hides shown controls (#1389): a mouse
 *     click on Play and on the title calls `play` once (from the button), and
 *     a touch tap on the bottom bar itself while playing sets
 *     `player-overlay--hidden`.
 * 89. A touch press the browser cancels (a drag it takes over for panning,
 *     #1390) leaves no press behind, so the next bare click counts as a mouse
 *     click: while paused, the calls to `play` and `player-overlay--hidden`
 *     before and after that click; while playing with the controls shown, the
 *     calls to `pause` and `player-overlay--hidden` after it.
 * 90. A touch or pen tap on an empty part of a bar hides shown controls the
 *     way a tap on the video does, and nothing else on a bar does (#1389):
 *     a. a touch tap on the top bar itself and a pen tap on the timeline
 *        wrapper while playing: `player-overlay--hidden` after each, and the
 *        calls to `play` and `pause`;
 *     b. a touch tap on the Back link, on the title and on the Mute button
 *        while playing: `player-overlay--hidden` after each, and the video's
 *        `muted` after the Mute tap;
 *     c. a mouse click on the bottom bar itself while playing:
 *        `player-overlay--hidden` and the calls to `play` and `pause`;
 *     d. a touch press on the bottom bar the browser cancels, then a bare
 *        click on it while playing: `player-overlay--hidden` and the calls to
 *        `play` and `pause`;
 *     e. a touch press on the bottom bar's empty part that no click follows,
 *        then a touch tap on Mute, then a bare click on the bottom bar while
 *        playing: the video's `muted` after the Mute tap and
 *        `player-overlay--hidden` after the bare click (the control's press
 *        cleared the stale one, #1396);
 *     f. a touch tap on the Subtitles menu inside the open Audio & subtitles
 *        panel and on the panel itself while playing:
 *        `player-overlay--hidden` after each tap (the open panel keeps the
 *        controls up regardless, so g is what tells the panel from a bar's
 *        empty part);
 *     g. a touch press on the Subtitles menu inside the open panel, or on the
 *        panel itself, that no click follows, then Escape closes the panel,
 *        then a bare click on the bottom bar while playing:
 *        `player-overlay--hidden` after Escape and after the bare click (the
 *        press on the panel noted nothing);
 *     h. a touch press on the bottom bar's empty part that no click follows,
 *        then a bare click on Mute, then a bare click on the bottom bar while
 *        playing: the video's `muted` and `player-overlay--hidden` after the
 *        Mute click and `player-overlay--hidden` after the bare click on the
 *        bar (the control's click alone cleared the stale press, #1396;
 *        before, that Mute click hid the controls).
 *
 * Leaving the player without a history loop: Back and Escape hand the Back
 * route to `onLeave`, which decides how to get there, and without it replace
 * the player's history entry, as the hand-over does:
 * 91. Given `onLeave`, Escape with nothing open calls it with the Back route
 *     and navigates nothing itself: `onLeave`'s calls and argument, the
 *     `fireEvent` return value, and `location.hash` (unchanged).
 * 92. Given `onLeave`, a click on `Back` calls it with the Back route instead
 *     of following the link: the link's `href`, the `fireEvent` return value
 *     (false), `onLeave`'s calls and argument, and `location.hash`
 *     (unchanged).
 * 93. Without `onLeave`, a click on `Back` and Escape each replace the
 *     player's entry with the Back route: after each, `location.hash` (the
 *     Back route) and `history.length` (unchanged).
 * 94. The hand-over replaces the player's entry with the next episode's, from
 *     `Play now` and from the overlay's Next episode inside the window alike:
 *     after each, `location.hash` (`next.href`) and `history.length`
 *     (unchanged).
 *
 * Full screen as playback starts on a phone or tablet (#30): with
 * `fullscreenOnPlay`, the first press of the overlay's `Play` on a paused
 * video also asks for full screen, in that same press:
 * 95. With element full screen offered, the document element goes full
 *     screen and the video plays: the number of calls to `requestFullscreen`,
 *     the element called on (`document.documentElement`, #57), and the
 *     number of calls to `play`.
 * 96. On an iPhone, where only the video can go full screen, Safari's own
 *     player takes over and the video plays: the number of calls to
 *     `webkitEnterFullscreen`, the element called on (the video), and the
 *     number of calls to `play`.
 * 97. Only once in the player's life: after pause and play again, and after
 *     leaving full screen and pressing play, the number of calls to
 *     `requestFullscreen` (still 1) and to `play`.
 * 98. Not when already in full screen, nor leaving it: with the document
 *     element made `document.fullscreenElement` after mount, the number of
 *     calls to `requestFullscreen` and `exitFullscreen` (none) and to `play`.
 * 99. Never with `fullscreenOnPlay` false, in either kind of browser: the
 *     number of calls to `requestFullscreen` and `webkitEnterFullscreen`
 *     (none) and to `play`.
 * 100. A refused request is swallowed and playback still starts: no unhandled
 *      rejection, the number of calls to `requestFullscreen` and to `play`.
 * 101. Without the prop, the device decides: on a touch device the number of
 *      calls to `requestFullscreen` (1); on a desktop and with no
 *      `matchMedia` (none).
 * 102. On an iPhone whose Safari refuses its player (it throws before the
 *      metadata is in), the first play still plays: the click does not
 *      throw, and the numbers of `play` and `webkitEnterFullscreen` calls
 *      (one each).
 *
 * Leaving full screen closes the player on a phone or tablet (#30): with
 * `fullscreenOnPlay`, leaving full screen hands the Back route to `onLeave`,
 * as the first `Play` entered it:
 * 103. Element full screen left: after a `fullscreenchange` to the document
 *      element and one to none, `onLeave`'s calls and argument.
 * 104. Safari's player closed on an iPhone: after the video's
 *      `webkitendfullscreen`, `onLeave`'s calls and argument.
 * 105. Never with `fullscreenOnPlay` false: after each kind of exit,
 *      `onLeave`'s call count (none).
 * 106. Not without having been in full screen: after a `fullscreenchange`
 *      with no element, `onLeave`'s call count (none).
 * 107. Not once the video has ended, so the Up next card can show: with the
 *      video's `ended` true, after each kind of exit, `onLeave`'s call count
 *      (none).
 * 108. Escape in full screen leaves it and, through that, the player, once:
 *      `exitFullscreen`'s call count after Escape, then `onLeave`'s calls and
 *      argument after the `fullscreenchange` to none.
 * 109. Back in full screen leaves once: the late `fullscreenchange` out of
 *      full screen, as the app ends it with the route change, does not leave
 *      a second time; `onLeave`'s call count after each.
 * 110. The overlay's Next episode in full screen, before the Up next window,
 *      moves to the next episode and the late `fullscreenchange` out of full
 *      screen does not leave it: `location.hash` (`next.href`) and
 *      `onLeave`'s call count (none) after the click and after the exit.
 * 111. The Up next card's `Play now` in full screen hands over the same way
 *      and the late exit does not leave either: `location.hash` (`next.href`)
 *      and `onLeave`'s call count (none) after the click and after the exit.
 *
 * Autoplay when a title opens (#53): the first `loadedmetadata` of a player
 * plays by itself, resume or not; a later one (a renewed URL on the same
 * `<video>`) plays only with `resume`:
 * 112. The first load with `startAt` and no `resume` seeks, then plays: the
 *      video's `currentTime`, the number of calls to `play` and the
 *      `currentTime` it saw.
 * 113. A refused autoplay is swallowed and leaves the overlay's Play to the
 *      viewer: no unhandled rejection, the calls to every `console` method
 *      (none), the button named `Play` while paused, and the number of calls
 *      to `play` after the load (one) and after pressing Play (two).
 * 114. A renewed URL's load plays again only with `resume`: the number of
 *      calls to `play` after the first load (one), after a renewal without
 *      `resume` (still one), and after one with it (two).
 * 115. With `fullscreenOnPlay`, autoplay never asks for full screen, but the
 *      first pressed Play still does (#30), in either kind of browser: the
 *      number of calls to `play`, `requestFullscreen` and
 *      `webkitEnterFullscreen` after the load (one, none, none) and after
 *      pressing Play (two, and one call of the browser's kind).
 *
 * A video stuck waiting for data (#56), on fake timers; when a stall is
 * reported is `useStallWatch.test.ts`'s, what it leads to `usePlayback`'s:
 * 116. A `waiting` while playing that lasts `STALL_RENEW_MS` reaches
 *      `onError` as a stall at the element's position: `onError`'s call count
 *      a millisecond before, then its calls and arguments (`currentTime`,
 *      `{ playing: true, stalled: true }`).
 * 117. The stall goes to the `onError` of the latest render: each of two
 *      mocks' calls after a rerender mid-stall.
 *
 * A buffering indicator while the video waits for data (#61), on fake
 * timers; the spinner is the overlay's `.player-overlay__buffering`:
 * 118. A `waiting` while playing shows the spinner, and one while paused
 *      does not: the number of spinners after `waiting` on a paused element
 *      (none), then after `play` and `waiting` on a playing one (one).
 * 119. Each of `playing`, `pause`, `ended` and `emptied` ends the wait: the
 *      number of spinners after `waiting` (one) and after the event (none).
 * 120. A `timeupdate` at the same position and a `progress` during a wait
 *      keep it shown, and a `timeupdate` after the position moved ends it
 *      (#63): the number of spinners after each.
 * 121. `reconnecting` shows the spinner with no `waiting`, and without it
 *      there is none: the number of spinners with `reconnecting` and
 *      without.
 * 122. A wait is announced through the player's one status only once it has
 *      lasted `BUFFERING_ANNOUNCE_MS` (2000 ms): the constant's value, the
 *      announcer's text a millisecond before (empty) and at it
 *      (`Buffering…`).
 * 123. A wait that ends sooner is never announced: the number of spinners
 *      mid-wait (one), and the announcer's text a millisecond before the
 *      delay, and well after it once `playing` ended the wait (empty).
 * 124. A wait announced, then ended by `playing`, `pause`, `ended` or
 *      `emptied`, leaves the status empty: the announcer's text after the
 *      delay (`Buffering…`) and after the event (empty).
 * 125. A second long wait is announced again: the announcer's text after the
 *      first wait ends (empty), a millisecond before the second one's delay
 *      (empty) and at it (`Buffering…`).
 * 126. `reconnecting` alone never announces a wait: the number of spinners
 *      (one) and the announcer's text three delays later (empty).
 * 127. A media `error` ends an announced wait and is still reported: the
 *      number of spinners after it (none), the announcer's text before it
 *      (`Buffering…`) and after it (empty), and `onError`'s calls and
 *      arguments (`currentTime`, `{ code: undefined, playing: true }`).
 * 128. A media `error` before the delay ends the wait unannounced: the
 *      number of spinners after it (none) and the announcer's text a delay
 *      later (empty).
 * 129. A second `waiting` during a wait does not restart the delay: the
 *      announcer's text a millisecond before the first `waiting`'s delay
 *      (empty) and at it (`Buffering…`).
 * 130. Unmounting mid-wait leaves no timer behind: `vi.getTimerCount()`
 *      after unmounting (0), the detached announcer's text a delay later
 *      (empty), and the calls to `console.error` (none).
 * 131. Only `Buffering…` is taken back as a wait ends: the announcer's text
 *      after the delay (`Buffering…`), after Mute during the wait (`Muted`)
 *      and after `playing` (still `Muted`).
 * 132. A wait while `reconnecting` draws one spinner, which stays after
 *      `playing` while `reconnecting` does and goes once it is false: the
 *      number of spinners after `waiting`, after `playing`, and after a
 *      rerender without `reconnecting`.
 * 133. A `play` during a wait keeps the spinner, and the wait is still
 *      announced: the number of spinners after `play` (one) and the
 *      announcer's text at the delay (`Buffering…`).
 *
 * Whether the video waits is decided by `useStallWatch` alone (#63), so the
 * spinner ends where the stall timer does, and `stalled` arms the timer
 * without drawing it:
 * 134. A wait announced, then ended by a `timeupdate` after the position
 *      moved, leaves the status empty: the announcer's text after the delay
 *      (`Buffering…`) and after the `timeupdate` (empty).
 * 135. A `loadstart` during a wait, a new `src` starting to load, ends it:
 *      the number of spinners after `waiting` (one) and after `loadstart`
 *      (none).
 * 136. A `stalled` while playing draws no spinner, since it also fires on a
 *      network idle while the buffer still plays: the number of spinners
 *      after it (none).
 * 137. A media `error` during a wait ends the stall watch too: `onError`'s
 *      calls and arguments `STALL_RENEW_MS` later (only the error's own,
 *      `{ code: undefined, playing: true }`, no stall).
 * 138. `emptied`, `playing` and `waiting` still mirror the element's play
 *      state, with no `pause` or `play` beside them (`emptied` pauses the
 *      element silently): the button named `Play` or `Pause` before and
 *      after each.
 *
 * A player mounted while the document element is already full screen, as the
 * tap on a link that opens it leaves a phone or tablet (#57):
 * 139. Its full-screen button reads `Exit full screen` at once, with
 *      `fullscreenOnPlay` and without: the number of buttons named `Exit
 *      full screen` (one) and `Full screen` (none).
 * 140. With `fullscreenOnPlay`, its first pressed Play neither asks for full
 *      screen again nor leaves it: the number of calls to
 *      `requestFullscreen` and `exitFullscreen` (none) and to `play` (one).
 * 141. With `fullscreenOnPlay`, full screen ending leaves the player once:
 *      after the `fullscreenchange` to none, `onLeave`'s calls and argument
 *      (the Back route).
 * 142. Not once the video has ended, so the Up next card can show: with
 *      `ended` true, after the `fullscreenchange` to none, `onLeave`'s call
 *      count (none).
 * 143. Not once it has routed away: after Back, then the `fullscreenchange`
 *      to none the route change brings, `onLeave`'s call count (one, from
 *      Back alone).
 * 144. Without `fullscreenOnPlay` (a desktop), full screen ending does not
 *      leave: `onLeave`'s call count (none), and the button named `Full
 *      screen` afterwards.
 *
 * One `<video>` for a run of episodes (#108): WebKit unlocks sound per
 * element, so under a `SharedVideoProvider` every player plays on the
 * provider's element rather than one of its own:
 * 145. The player plays on the provider's element, which stays in the
 *      provider's host when the player unmounts (#120), parked, paused once
 *      and with its `src`, and the next player under that provider plays on
 *      it again: that the one `<video>` is the element `useSharedVideo`
 *      returns; after the unmount its `isConnected` (true), its
 *      `parentElement` (the `.player__video-host--shared`), that host's
 *      class `player__video-host--parked` (present), the elements `pause`
 *      was called on (that element, once) and its `src` attribute (the
 *      first URL); that the next player's one `<video>` is that element with
 *      the next URL as `src`, in the same host, no longer parked; and the
 *      elements `play` was called on after each player's first
 *      `loadedmetadata` (that element, then that element again).
 * 146. One player replaced by the next in a single commit, as the Up next
 *      hand-over does, records where the first stopped before the next URL
 *      reloads the element: the first player's `unmount` samples (one, at the
 *      position it stopped, not 0), and the element's `src` attribute and
 *      `currentTime` afterwards (the next URL, 0). The element's position
 *      reads 0 once its `src` is the next URL, as a browser's load resets it,
 *      so setting `src` before the replaced player's passive clean-ups ran
 *      (a layout effect) would record the hand-over at 0.
 * 147. A player mounted on a shared element the viewer had muted at volume
 *      0.4 draws that from its first render, before any media event, and not
 *      the element's play state, position or length (#123): the button named
 *      `Unmute` (one) and `Mute` (none), the Volume slider's `value` (`0`)
 *      and `aria-valuetext` (`0%`), as the overlay draws a muted element, the
 *      button named `Play`, the elapsed text (`0:00`) and the Seek slider's
 *      `max` (`0`), with the element still playing at 1234.5 s of 5400 s.
 * 148. The same for an unmuted element at 0.4: the button named `Mute` (one)
 *      and `Unmute` (none), the Volume slider's `value` (`0.4`) and
 *      `aria-valuetext` (`40%`), the elapsed text (`0:00`) and the Seek
 *      slider's `max` (`0`).
 *
 * The provider lets go of the signed stream URL when it unmounts (#121), and
 * only then: `load()`, which jsdom does not implement, is stood in for every
 * shared-video test by `stubMediaLoad` (`../testing/media.ts`), recording the
 * element and its `src` attribute at the call and resetting the position to
 * 0 as a browser's load does (scenario 145 pins the other half, a player
 * unmounted under a provider that stays keeping `src`). The `pause()` a
 * player under a provider calls as it leaves (#120) is stood in the same way,
 * by `stubMediaPause`, for every shared-video test:
 * 149. Unmounting the provider with a player on its element clears the URL
 *      and reloads the element once, after the URL is gone: the element's
 *      `src` attribute after the unmount (none), and each `load()` call's
 *      element and `src` then (one, that element, none).
 * 150. The player's `unmount` sample is taken before the provider reloads
 *      the element, whose `load()` resets the position to 0 as a browser's
 *      does: at 754 s of 5400 s, the `unmount` samples (one, at 754, not 0),
 *      the number of `load()` calls (one), and the sample's call order
 *      against the `load()` call's (earlier).
 * 151. A hand-over under a provider that stays mounted never clears or
 *      reloads the element from the provider: the `src` attribute when the
 *      first player's `unmount` sample is taken (the first URL), after the
 *      swap (the next URL), and the number of `load()` calls (none).
 *
 * The element never leaves the page while its provider lives (#120): on an
 * iPhone, Safari's own full-screen player belongs to the element and closes
 * when it is detached, so the provider holds it in a host of its own and a
 * player only plays on it. "Never detached" is watched with a
 * `MutationObserver` on the document (child lists, whole subtree), which sees
 * a removal and re-insertion inside one commit that `isConnected` read
 * afterwards would miss:
 * 152. While a player is mounted, the element sits in the provider's host,
 *      not in the player's stage, the host is not parked, the stage is marked
 *      hosted and its own host is rendered empty: the element's
 *      `parentElement` (the `.player__video-host--shared`), whether the
 *      player's root contains it (no), that host's class
 *      `player__video-host--parked` (absent), the root's class
 *      `player--hosted` (present), and the child count of the root's own
 *      `.player__video-host` (zero).
 * 153. One player replaced by the next in a single commit, as the Up next
 *      hand-over does, never takes the element out of the page: the nodes
 *      the observer saw removed that are or hold the element (none), its
 *      `isConnected` (true) and `parentElement` (the shared host) after the
 *      swap, the host's parked class (absent), and the elements `pause` was
 *      called on (that element, once, by the player that left).
 * 154. The player's own, now empty, host is still the press surface: a mouse
 *      click on it plays and a touch tap on it while playing hides the shown
 *      controls: `play`'s call count after the click (one) and after the
 *      tap (still one), and `player-overlay--hidden` after the tap
 *      (present).
 * 155. The subtitle `<track>` still lands inside the provider's element: the
 *      `<track>` elements inside it (one) and its `src` (the Blob URL).
 * 156. Outside a provider nothing changes: the player attaches its own
 *      element to its own host while mounted and takes it out on unmount,
 *      without pausing it itself: the element's `parentElement` (the root's
 *      `.player__video-host`), the root's class `player--hosted` (absent),
 *      and after the unmount the element's `isConnected` (false) and
 *      `pause`'s call count (none).
 *
 * Since the first load plays, every test that fires `loadedmetadata` stubs
 * `play`, which jsdom does not implement.
 */
import type { components } from "@media-player/api-client";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import type { ReactElement, ReactNode } from "react";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  onTestFinished,
  vi,
} from "vitest";

import { flush } from "../testing/async";
import {
  stubDevice,
  stubElementFullscreen,
  stubVideoFullscreen,
} from "../testing/fullscreen";
import {
  type MediaLoad,
  stubMediaLoad,
  stubMediaPause,
} from "../testing/media";
// Type-only, so this file still loads, and its other tests still run, before
// that module exists.
import type { NextUp } from "./nextEpisode";
import { BUFFERING_ANNOUNCE_MS, Player, type PlayerProps } from "./Player";
import { SharedVideoProvider, useSharedVideo } from "./sharedVideo";
import type { PlaybackContext } from "./usePlayback";
// Type-only, so this file still loads, and its other tests still run, before
// that module exists.
import type { PlaybackSample } from "./useProgressRecorder";
import { STALL_RENEW_MS } from "./useStallWatch";

/** One subtitle track as `mediaInfo.subtitleTracks` lists it. */
type SubtitleTrack = components["schemas"]["SubtitleTrack"];

/** A selectable default French track and a selectable forced sidecar with no language. */
const SUBTITLE_TRACKS: SubtitleTrack[] = [
  {
    source: "embedded",
    id: "sb_fr",
    language: "fr",
    default: true,
    forced: false,
    hearingImpaired: false,
  },
  {
    source: "sidecar",
    id: "sb_none",
    default: false,
    forced: true,
    hearingImpaired: false,
  },
];

/** The Blob URL a test pretends `useSubtitle` made from the chosen file. */
const SUBTITLE_SRC = "blob:fixture/subtitle-1";

/**
 * A relative `/stream/{token}` URL standing in for what `createStreamUrl`
 * returns. Distinctive enough that a substring match on it in storage or
 * console output can only be a leak.
 */
const STREAM_URL = "/stream/abc.def";

/** The console methods a stray log of the stream URL could go through. */
const CONSOLE_METHODS = ["log", "info", "warn", "error", "debug"] as const;

afterEach(() => {
  // Vitest globals are off, so Testing Library cannot register its auto-cleanup;
  // see web/src/README.md "How it works".
  cleanup();
  vi.restoreAllMocks();
  localStorage.clear();
  sessionStorage.clear();
});

/**
 * Returns the only `<video>` in `container`, failing the test if there is
 * not exactly one.
 *
 * @param container - The element `render` mounted the component into.
 * @returns The single video element.
 */
function onlyVideo(container: HTMLElement): HTMLVideoElement {
  const videos = container.querySelectorAll("video");
  expect(videos.length).toBe(1);
  const video = videos[0];
  if (video === undefined) {
    throw new Error("expected a <video> element");
  }
  return video;
}

/**
 * Whether one console argument carries the stream URL anywhere inside it.
 *
 * `String(arg)` alone turns an object into `[object Object]` and would miss a
 * URL nested in a logged object, so objects are serialised first. A value
 * JSON cannot serialise (a cycle, a BigInt) falls back to `String`.
 */
function mentionsStreamUrl(arg: unknown): boolean {
  if (typeof arg === "object" && arg !== null) {
    try {
      return JSON.stringify(arg).includes(STREAM_URL);
    } catch {
      // A cyclic object cannot be serialised, and String() of it is only
      // "[object Object]", which never mentions anything.
      return false;
    }
  }
  return String(arg).includes(STREAM_URL);
}

/**
 * Gives `video` a plain, writable `currentTime` starting at `seconds`. jsdom
 * does not play media, so its own `currentTime` cannot be relied on to hold a
 * position; an own property lets the test set where playback "is" and read
 * back where the component seeked to.
 *
 * @param video - The element under test.
 * @param seconds - The position to start from.
 */
function stubCurrentTime(video: HTMLVideoElement, seconds: number): void {
  Object.defineProperty(video, "currentTime", {
    value: seconds,
    writable: true,
    configurable: true,
  });
}

/** The name of the panel button and of the panel group. */
const PANEL = "Audio & subtitles";

/**
 * Opens the overlay's `Audio & subtitles` panel if its button is shown and
 * the panel is closed; does nothing when there is no panel to open.
 */
function openPanel(): void {
  const toggle = screen.queryByRole("button", { name: PANEL });
  if (toggle !== null && toggle.getAttribute("aria-expanded") !== "true") {
    fireEvent.click(toggle);
  }
}

/**
 * The text of every `status` role on the page: the player's announcer, the
 * subtitle failure and any status of the page around it.
 *
 * @returns Each status's `textContent`.
 */
function statusTexts(): string[] {
  return screen.getAllByRole("status").map((status) => status.textContent);
}

describe("Player", () => {
  it("gives exactly one video the stream URL with inline playback and metadata preload, and no native controls", () => {
    // Asserts: video count, src, absence of controls, playsinline, preload attributes.
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} />,
    );

    const video = onlyVideo(container);
    expect(video.getAttribute("src")).toBe(STREAM_URL);
    expect(video.hasAttribute("controls")).toBe(false);
    expect(video.hasAttribute("playsinline")).toBe(true);
    expect(video.getAttribute("preload")).toBe("metadata");
  });

  it("renders an untrusted title as literal text rather than markup", () => {
    // Asserts: container textContent contains the raw markup; no <b> element.
    const title = "<b>x</b>";
    const { container } = render(
      <Player title={title} streamUrl={STREAM_URL} />,
    );

    expect(container.textContent).toContain(title);
    expect(container.querySelector("b")).toBeNull();
  });

  it("does not persist or log the stream URL while rendering", () => {
    // Asserts: storage lengths are zero; no console call mentions the URL.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );

    render(<Player title="Film" streamUrl={STREAM_URL} />);

    expect(localStorage.length).toBe(0);
    expect(sessionStorage.length).toBe(0);
    const leakingCalls = spies
      .flatMap((spy) => spy.mock.calls)
      .filter((args) => args.some((arg) => mentionsStreamUrl(arg)));
    expect(leakingCalls).toEqual([]);
  });

  it("reports a media error with the position playback stopped at", () => {
    // Asserts: onError call count and its argument (video.currentTime).
    const onError = vi.fn();
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} onError={onError} />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 33.5);

    fireEvent.error(video);

    expect(onError).toHaveBeenCalledTimes(1);
    // jsdom exposes no MediaError and starts paused, hence no code and not playing.
    expect(onError).toHaveBeenCalledWith(33.5, {
      code: undefined,
      playing: false,
    });
  });

  it("seeks to startAt and resumes playback once metadata loads, then reports it loaded", () => {
    // Asserts: video.currentTime; play call count and the currentTime it saw; onLoaded count and order.
    const seenAtPlay: number[] = [];
    const play = vi
      .spyOn(HTMLMediaElement.prototype, "play")
      .mockImplementation(function (this: HTMLMediaElement) {
        seenAtPlay.push(this.currentTime);
        return Promise.resolve();
      });
    const onLoaded = vi.fn();
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        startAt={40}
        resume
        onLoaded={onLoaded}
      />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 0);

    fireEvent.loadedMetadata(video);

    expect(video.currentTime).toBe(40);
    expect(play).toHaveBeenCalledTimes(1);
    expect(seenAtPlay).toEqual([40]);
    expect(onLoaded).toHaveBeenCalledTimes(1);
    const playOrder =
      play.mock.invocationCallOrder[0] ?? Number.POSITIVE_INFINITY;
    const loadedOrder =
      onLoaded.mock.invocationCallOrder[0] ?? Number.NEGATIVE_INFINITY;
    expect(playOrder).toBeLessThan(loadedOrder);
  });

  it("plays a title as it opens without seeking, then reports it loaded", () => {
    // Asserts: video.currentTime unchanged; play call count one; onLoaded call count and order after play.
    const play = vi
      .spyOn(HTMLMediaElement.prototype, "play")
      .mockImplementation(() => Promise.resolve());
    const onLoaded = vi.fn();
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} onLoaded={onLoaded} />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 0);

    fireEvent.loadedMetadata(video);

    expect(video.currentTime).toBe(0);
    expect(play).toHaveBeenCalledTimes(1);
    expect(onLoaded).toHaveBeenCalledTimes(1);
    const playOrder =
      play.mock.invocationCallOrder[0] ?? Number.POSITIVE_INFINITY;
    const loadedOrder =
      onLoaded.mock.invocationCallOrder[0] ?? Number.NEGATIVE_INFINITY;
    expect(playOrder).toBeLessThan(loadedOrder);
  });

  it("swallows a refused play() without an unhandled rejection or a console message", async () => {
    // Asserts: play call count; onLoaded call count; no console calls of any method.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    const play = vi
      .spyOn(HTMLMediaElement.prototype, "play")
      .mockImplementation(() =>
        Promise.reject(new DOMException("autoplay refused", "NotAllowedError")),
      );
    const onLoaded = vi.fn();
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        startAt={10}
        resume
        onLoaded={onLoaded}
      />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 0);

    await act(async () => {
      fireEvent.loadedMetadata(video);
      // Let the rejected promise's handlers run before asserting.
      await new Promise((resolve) => setTimeout(resolve, 0));
    });

    expect(play).toHaveBeenCalledTimes(1);
    expect(onLoaded).toHaveBeenCalledTimes(1);
    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);
  });

  it("reports the element's error code and that it was playing", () => {
    // Asserts: onError call count and its arguments (currentTime, code, playing).
    const onError = vi.fn();
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} onError={onError} />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 21);
    // jsdom has no MediaError and never plays, so both are stubbed as own properties.
    Object.defineProperty(video, "error", {
      value: { code: 2 },
      configurable: true,
    });
    Object.defineProperty(video, "paused", {
      value: false,
      configurable: true,
    });

    fireEvent.error(video);

    expect(onError).toHaveBeenCalledTimes(1);
    expect(onError).toHaveBeenCalledWith(21, { code: 2, playing: true });
  });
});

describe("Player subtitles", () => {
  it("shows no subtitle menu and no track without the subtitles prop", () => {
    // Asserts: select count; track count.
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} />,
    );

    expect(container.querySelectorAll("select").length).toBe(0);
    expect(container.querySelectorAll("track").length).toBe(0);
  });

  it("puts the Subtitles menu after the video, showing the selection", () => {
    // Asserts: the combobox named Subtitles; its value; document order after the video.
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={{
          tracks: SUBTITLE_TRACKS,
          selected: 0,
          onSelect: vi.fn(),
          src: null,
          failed: false,
        }}
      />,
    );

    openPanel();
    const select = screen.getByRole<HTMLSelectElement>("combobox", {
      name: "Subtitles",
    });
    expect(select.value).toBe("0");
    const video = onlyVideo(container);
    expect(
      video.compareDocumentPosition(select) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
  });

  it("gives the video one default subtitles track on the loaded Blob URL", () => {
    // Asserts: track count inside the video; kind, src, default, srclang, label attributes.
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={{
          tracks: SUBTITLE_TRACKS,
          selected: 0,
          onSelect: vi.fn(),
          src: SUBTITLE_SRC,
          failed: false,
        }}
      />,
    );

    const tracks = onlyVideo(container).querySelectorAll("track");
    expect(tracks.length).toBe(1);
    expect(container.querySelectorAll("track").length).toBe(1);
    const element = tracks[0];
    expect(element?.getAttribute("kind")).toBe("subtitles");
    expect(element?.getAttribute("src")).toBe(SUBTITLE_SRC);
    expect(element?.hasAttribute("default")).toBe(true);
    expect(element?.getAttribute("srclang")).toBe("fr");
    expect(element?.getAttribute("label")).toBe("French");
  });

  it("omits srclang for a selected track without a language", () => {
    // Asserts: srclang presence; label attribute.
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={{
          tracks: SUBTITLE_TRACKS,
          selected: 1,
          onSelect: vi.fn(),
          src: SUBTITLE_SRC,
          failed: false,
        }}
      />,
    );

    const tracks = onlyVideo(container).querySelectorAll("track");
    expect(tracks.length).toBe(1);
    const element = tracks[0];
    expect(element?.hasAttribute("srclang")).toBe(false);
    expect(element?.getAttribute("label")).toBe("Unknown language (forced)");
  });

  it("offers the menu but no track while the selected subtitle has not loaded", () => {
    // Asserts: the combobox named Subtitles; track count.
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={{
          tracks: SUBTITLE_TRACKS,
          selected: 0,
          onSelect: vi.fn(),
          src: null,
          failed: false,
        }}
      />,
    );

    openPanel();
    expect(screen.getByRole("combobox", { name: "Subtitles" })).toBeDefined();
    expect(container.querySelectorAll("track").length).toBe(0);
  });

  it("says when the subtitle could not be loaded, without the panel open", () => {
    // Asserts: the text of one of the status roles.
    render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={{
          tracks: SUBTITLE_TRACKS,
          selected: 0,
          onSelect: vi.fn(),
          src: null,
          failed: true,
        }}
      />,
    );

    expect(statusTexts()).toContain("Subtitles couldn't be loaded.");
  });

  it("reports the viewer's choice from the menu", () => {
    // Asserts: onSelect call count and argument.
    const onSelect = vi.fn();
    render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={{
          tracks: SUBTITLE_TRACKS,
          selected: 0,
          onSelect,
          src: null,
          failed: false,
        }}
      />,
    );

    openPanel();
    fireEvent.change(screen.getByRole("combobox", { name: "Subtitles" }), {
      target: { value: "" },
    });

    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onSelect).toHaveBeenCalledWith(null);
  });

  it("omits srclang for a selected track whose language is an empty string", () => {
    // Asserts: srclang presence; label attribute.
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={{
          tracks: [
            {
              source: "embedded",
              id: "sb_blank",
              language: "",
              default: true,
              forced: false,
              hearingImpaired: false,
            },
          ],
          selected: 0,
          onSelect: vi.fn(),
          src: SUBTITLE_SRC,
          failed: false,
        }}
      />,
    );

    const element = onlyVideo(container).querySelector("track");
    expect(element?.hasAttribute("srclang")).toBe(false);
    expect(element?.getAttribute("label")).toBe("Unknown language");
  });
});

describe("Player subtitle track mode", () => {
  /** What `HTMLTrackElement.prototype` held for `track` before a test replaced it. */
  const originalTrack = Object.getOwnPropertyDescriptor(
    HTMLTrackElement.prototype,
    "track",
  );

  afterEach(() => {
    if (originalTrack === undefined) {
      Reflect.deleteProperty(HTMLTrackElement.prototype, "track");
    } else {
      Object.defineProperty(HTMLTrackElement.prototype, "track", originalTrack);
    }
  });

  /**
   * Makes every `<track>` element expose `textTrack` as its `track`, standing
   * in for the `TextTrack` jsdom does not implement.
   *
   * @param textTrack - What `element.track` returns; undefined as in jsdom.
   */
  function stubTextTrack(textTrack: { mode: string } | null | undefined): void {
    Object.defineProperty(HTMLTrackElement.prototype, "track", {
      configurable: true,
      get: () => textTrack,
    });
  }

  /**
   * The subtitles prop for a loaded French track at `src`.
   *
   * @param src - The Blob URL of the loaded file.
   * @returns The prop.
   */
  function loaded(src: string) {
    return {
      tracks: SUBTITLE_TRACKS,
      selected: 0,
      onSelect: vi.fn(),
      src,
      failed: false,
    };
  }

  it("switches the mounted track's TextTrack to showing, and again after a new src remounts it", () => {
    // Asserts: TextTrack.mode after mount and after a rerender with another src.
    const textTrack = { mode: "disabled" };
    stubTextTrack(textTrack);

    const { rerender } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={loaded(SUBTITLE_SRC)}
      />,
    );
    expect(textTrack.mode).toBe("showing");

    textTrack.mode = "disabled";
    rerender(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={loaded("blob:fixture/subtitle-2")}
      />,
    );
    expect(textTrack.mode).toBe("showing");
  });

  it.each([
    { label: "a null TextTrack", textTrack: null },
    { label: "no TextTrack at all", textTrack: undefined },
  ])("still renders the track with $label", ({ textTrack }) => {
    // Asserts: no throw on mount and unmount; track count and src.
    stubTextTrack(textTrack);

    const { container, unmount } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        subtitles={loaded(SUBTITLE_SRC)}
      />,
    );

    const tracks = onlyVideo(container).querySelectorAll("track");
    expect(tracks.length).toBe(1);
    expect(tracks[0]?.getAttribute("src")).toBe(SUBTITLE_SRC);
    expect(() => unmount()).not.toThrow();
  });
});

/** One audio track as `mediaInfo.audioTracks` lists it. */
type AudioTrack = components["schemas"]["AudioTrack"];

/** A playable default English stereo track and a playable German 5.1 one. */
const AUDIO_TRACKS: AudioTrack[] = [
  {
    index: 1,
    language: "en",
    channels: 2,
    default: true,
    forced: false,
    playable: true,
  },
  {
    index: 2,
    language: "de",
    channels: 6,
    default: false,
    forced: false,
    playable: true,
  },
];

/** One entry of a stubbed `video.audioTracks`: only `enabled` matters to the player. */
interface FakeBrowserTrack {
  /** Whether the browser plays this track. */
  enabled: boolean;
}

/**
 * Gives `video` an own `audioTracks`, standing in for Safari's
 * `AudioTrackList` (jsdom's is an empty array). Configurable, so a later call
 * can replace it as Safari rebuilds the list for a new `src`.
 *
 * @param video - The rendered element.
 * @param list - The fake list, or undefined for a browser without one.
 */
function stubAudioTracks(
  video: HTMLVideoElement,
  list: FakeBrowserTrack[] | undefined,
): void {
  Object.defineProperty(video, "audioTracks", {
    value: list,
    configurable: true,
  });
}

/**
 * A fresh fake browser list with the first entry enabled, as a browser
 * starts out on the file's default track.
 *
 * @param length - How many entries the list holds.
 * @returns The list.
 */
function browserList(length: number): FakeBrowserTrack[] {
  return Array.from({ length }, (_, position) => ({
    enabled: position === 0,
  }));
}

/**
 * Reads every entry's `enabled` flag, so one `toEqual` checks them all.
 *
 * @param list - The fake list.
 * @returns The flags, in order.
 */
function enabledFlags(list: FakeBrowserTrack[]): boolean[] {
  return list.map((entry) => entry.enabled);
}

/**
 * Returns the Audio combobox, opening the panel first if there is one, or
 * null when it is not rendered.
 *
 * @returns The select labelled `Audio`, or null.
 */
function audioMenu(): HTMLSelectElement | null {
  openPanel();
  return screen.queryByRole<HTMLSelectElement>("combobox", {
    name: "Audio",
  });
}

describe("Player audio", () => {
  beforeEach(() => {
    // The first loadedmetadata plays (#53), and jsdom implements no play().
    stubPlayback();
  });

  it("shows no Audio menu without the audio prop, even once metadata loads", () => {
    // Asserts: the combobox named Audio is absent.
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} />,
    );
    const video = onlyVideo(container);
    stubAudioTracks(video, browserList(2));

    fireEvent.loadedMetadata(video);

    expect(audioMenu()).toBeNull();
  });

  it("shows no Audio menu and switches nothing before metadata loads", () => {
    // Asserts: the combobox named Audio is absent; enabled flags unchanged.
    const list = browserList(2);
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        audio={{ tracks: AUDIO_TRACKS, selected: 1, onSelect: vi.fn() }}
      />,
    );
    stubAudioTracks(onlyVideo(container), list);

    expect(audioMenu()).toBeNull();
    expect(enabledFlags(list)).toEqual([true, false]);
  });

  it("shows the Audio menu on the choice and enables only that browser track once metadata loads", () => {
    // Asserts: the combobox named Audio and its value; each list entry's enabled flag.
    const list = browserList(2);
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        audio={{ tracks: AUDIO_TRACKS, selected: 1, onSelect: vi.fn() }}
      />,
    );
    const video = onlyVideo(container);
    stubAudioTracks(video, list);

    fireEvent.loadedMetadata(video);

    expect(audioMenu()?.value).toBe("1");
    expect(enabledFlags(list)).toEqual([false, true]);
  });

  it("shows no Audio menu and does not throw for a browser without audioTracks", () => {
    // Asserts: no throw on loadedmetadata; the combobox named Audio is absent.
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        audio={{ tracks: AUDIO_TRACKS, selected: 1, onSelect: vi.fn() }}
      />,
    );
    const video = onlyVideo(container);
    stubAudioTracks(video, undefined);

    expect(() => fireEvent.loadedMetadata(video)).not.toThrow();
    expect(audioMenu()).toBeNull();
  });

  it("leaves a browser list that does not match the tracks alone and shows no menu", () => {
    // Asserts: the combobox named Audio is absent; each entry's enabled flag unchanged.
    const list = [{ enabled: true }, { enabled: false }, { enabled: true }];
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        audio={{ tracks: AUDIO_TRACKS, selected: 1, onSelect: vi.fn() }}
      />,
    );
    const video = onlyVideo(container);
    stubAudioTracks(video, list);

    fireEvent.loadedMetadata(video);

    expect(audioMenu()).toBeNull();
    expect(enabledFlags(list)).toEqual([true, false, true]);
  });

  it("moves the enabled browser track when the selection changes", () => {
    // Asserts: each list entry's enabled flag after a rerender with selected 0.
    const list = browserList(2);
    const { container, rerender } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        audio={{ tracks: AUDIO_TRACKS, selected: 1, onSelect: vi.fn() }}
      />,
    );
    const video = onlyVideo(container);
    stubAudioTracks(video, list);
    fireEvent.loadedMetadata(video);
    expect(enabledFlags(list)).toEqual([false, true]);

    rerender(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        audio={{ tracks: AUDIO_TRACKS, selected: 0, onSelect: vi.fn() }}
      />,
    );

    expect(enabledFlags(list)).toEqual([true, false]);
    expect(audioMenu()?.value).toBe("0");
  });

  it("applies the choice to the list a new stream URL rebuilds once its metadata loads", () => {
    // Asserts: each entry of the fresh list's enabled flag.
    const audio = { tracks: AUDIO_TRACKS, selected: 1, onSelect: vi.fn() };
    const { container, rerender } = render(
      <Player title="Film" streamUrl={STREAM_URL} audio={audio} />,
    );
    const video = onlyVideo(container);
    stubAudioTracks(video, browserList(2));
    fireEvent.loadedMetadata(video);

    rerender(
      <Player title="Film" streamUrl="/stream/renewed.sig" audio={audio} />,
    );
    const fresh = browserList(2);
    stubAudioTracks(video, fresh);
    fireEvent.loadedMetadata(video);

    expect(enabledFlags(fresh)).toEqual([false, true]);
  });

  it("reports the viewer's choice from the Audio menu", () => {
    // Asserts: onSelect call count and argument.
    const onSelect = vi.fn();
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        audio={{ tracks: AUDIO_TRACKS, selected: 1, onSelect }}
      />,
    );
    const video = onlyVideo(container);
    stubAudioTracks(video, browserList(2));
    fireEvent.loadedMetadata(video);

    const menu = audioMenu();
    if (menu === null) {
      throw new Error("expected the Audio menu after loadedmetadata");
    }
    fireEvent.change(menu, { target: { value: "0" } });

    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onSelect).toHaveBeenCalledWith(0);
  });
});

describe("Player audio after metadata has loaded", () => {
  beforeEach(() => {
    // The first loadedmetadata plays (#53), and jsdom implements no play().
    stubPlayback();
  });

  it("hides the Audio menu once the tracks no longer line up with the browser's list", () => {
    // Asserts: the combobox named Audio before and after a rerender with three tracks.
    const { container, rerender } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        audio={{ tracks: AUDIO_TRACKS, selected: 0, onSelect: vi.fn() }}
      />,
    );
    const video = onlyVideo(container);
    stubAudioTracks(video, browserList(2));
    fireEvent.loadedMetadata(video);
    expect(audioMenu()).not.toBeNull();

    const third: AudioTrack = {
      index: 3,
      language: "fr",
      default: false,
      forced: false,
      playable: true,
    };
    rerender(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        audio={{
          tracks: [...AUDIO_TRACKS, third],
          selected: 0,
          onSelect: vi.fn(),
        }}
      />,
    );

    expect(audioMenu()).toBeNull();
  });

  it("hides the Audio menu when audio is removed, and waits for the next load once it returns", () => {
    // Asserts: the combobox named Audio after removal, after re-adding, and after a new loadedmetadata.
    const audio = { tracks: AUDIO_TRACKS, selected: 0, onSelect: vi.fn() };
    const { container, rerender } = render(
      <Player title="Film" streamUrl={STREAM_URL} audio={audio} />,
    );
    const video = onlyVideo(container);
    stubAudioTracks(video, browserList(2));
    fireEvent.loadedMetadata(video);
    expect(audioMenu()).not.toBeNull();

    rerender(<Player title="Film" streamUrl={STREAM_URL} />);
    expect(audioMenu()).toBeNull();

    rerender(<Player title="Film" streamUrl={STREAM_URL} audio={audio} />);
    expect(audioMenu()).toBeNull();

    fireEvent.loadedMetadata(video);
    expect(audioMenu()).not.toBeNull();
  });

  it("shows the Audio menu with no value and moves no track when no track is playable", () => {
    // Asserts: the combobox named Audio and its value; each entry's enabled flag.
    // Every track unplayable, as the only case in which useAudio chooses null.
    const unplayable = AUDIO_TRACKS.map((entry) => ({
      ...entry,
      playable: false,
    }));
    const list = browserList(2);
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        audio={{ tracks: unplayable, selected: null, onSelect: vi.fn() }}
      />,
    );
    const video = onlyVideo(container);
    stubAudioTracks(video, list);

    fireEvent.loadedMetadata(video);

    expect(audioMenu()?.value).toBe("");
    expect(enabledFlags(list)).toEqual([true, false]);
  });
});

/**
 * A fake browser list that, like Safari's `AudioTrackList`, can be listened
 * to for `change`, with a way to fire that event as the native picker would.
 *
 * @param length - How many entries the list holds; the first starts enabled.
 * @returns The list and a function that dispatches its `change` event.
 */
function eventedBrowserList(length: number): {
  list: FakeBrowserTrack[];
  fireChange: () => void;
} {
  const target = new EventTarget();
  const list = Object.assign(browserList(length), {
    addEventListener: target.addEventListener.bind(target),
    removeEventListener: target.removeEventListener.bind(target),
  });
  return {
    list,
    fireChange: () => {
      act(() => {
        target.dispatchEvent(new Event("change"));
      });
    },
  };
}

describe("Player audio switched in the native controls", () => {
  beforeEach(() => {
    // The first loadedmetadata plays (#53), and jsdom implements no play().
    stubPlayback();
  });

  it("reports a track Safari's own picker switched to as the viewer's choice", () => {
    // Asserts: onSelect call count and argument after the list's change event.
    const onSelect = vi.fn();
    const { list, fireChange } = eventedBrowserList(2);
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        audio={{ tracks: AUDIO_TRACKS, selected: 1, onSelect }}
      />,
    );
    const video = onlyVideo(container);
    stubAudioTracks(video, list);
    fireEvent.loadedMetadata(video);

    list[0] = { enabled: true };
    list[1] = { enabled: false };
    fireChange();

    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onSelect).toHaveBeenCalledWith(0);
  });

  it("reports nothing when the change leaves the chosen track playing", () => {
    // Asserts: onSelect is not called for the player's own switch.
    const onSelect = vi.fn();
    const { list, fireChange } = eventedBrowserList(2);
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        audio={{ tracks: AUDIO_TRACKS, selected: 1, onSelect }}
      />,
    );
    const video = onlyVideo(container);
    stubAudioTracks(video, list);
    fireEvent.loadedMetadata(video);

    fireChange();

    expect(onSelect).not.toHaveBeenCalled();
  });

  it("reports nothing when the change leaves no track enabled", () => {
    // Asserts: onSelect is not called when the list has no enabled entry.
    const onSelect = vi.fn();
    const { list, fireChange } = eventedBrowserList(2);
    const { container } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        audio={{ tracks: AUDIO_TRACKS, selected: 1, onSelect }}
      />,
    );
    const video = onlyVideo(container);
    stubAudioTracks(video, list);
    fireEvent.loadedMetadata(video);

    list[0] = { enabled: false };
    list[1] = { enabled: false };
    fireChange();

    expect(onSelect).not.toHaveBeenCalled();
  });

  it("stops listening once the player unmounts", () => {
    // Asserts: onSelect is not called for a change after unmount.
    const onSelect = vi.fn();
    const { list, fireChange } = eventedBrowserList(2);
    const { container, unmount } = render(
      <Player
        title="Film"
        streamUrl={STREAM_URL}
        audio={{ tracks: AUDIO_TRACKS, selected: 1, onSelect }}
      />,
    );
    const video = onlyVideo(container);
    stubAudioTracks(video, list);
    fireEvent.loadedMetadata(video);
    unmount();

    list[0] = { enabled: true };
    list[1] = { enabled: false };
    fireChange();

    expect(onSelect).not.toHaveBeenCalled();
  });
});

/** The heading and back route of a movie, as `usePlayback` builds it. */
const MOVIE_CONTEXT: PlaybackContext = {
  name: "The Third Man",
  seriesTitle: null,
  episodeLabel: null,
  backHref: "#/title/movie/42",
};

/** The heading and back route of an episode. */
const EPISODE_CONTEXT: PlaybackContext = {
  name: "The Wench Is Dead",
  seriesTitle: "Inspector Morse",
  episodeLabel: "S4:E1",
  backHref: "#/title/series/series-1",
};

/** The hash the player is opened on in the overlay tests. */
const PLAY_HASH = "#/play/movie/42";

/** Media state a test sets on the `<video>`; each becomes a writable own property. */
interface MediaValues {
  /** The position, in seconds. */
  currentTime?: number;
  /** The length, in seconds. */
  duration?: number;
  /** The level, 0 to 1. */
  volume?: number;
  /** Whether the sound is off. */
  muted?: boolean;
  /** Whether playback is paused. */
  paused?: boolean;
  /** Whether playback has reached the end. */
  ended?: boolean;
  /** The buffered ranges. */
  buffered?: {
    length: number;
    start: (index: number) => number;
    end: (index: number) => number;
  };
}

/**
 * Gives `video` writable own properties for `values`. jsdom plays nothing,
 * keeps `duration` NaN and `paused` true, and fires `volumechange` late for
 * its own `volume` and `muted`; own properties let the test set where
 * playback is and read back what the player wrote, and leave every media
 * event to the test.
 *
 * @param video - The element under test.
 * @param values - The properties to set.
 */
function stubMedia(video: HTMLVideoElement, values: MediaValues): void {
  for (const [name, value] of Object.entries(values)) {
    Object.defineProperty(video, name, {
      value,
      writable: true,
      configurable: true,
    });
  }
}

/**
 * Marks the video playing or paused and fires the matching media event, as a
 * browser does once `play()` or `pause()` takes effect.
 *
 * @param video - The element under test.
 * @param playing - Whether it now plays.
 */
function setPlaying(video: HTMLVideoElement, playing: boolean): void {
  stubMedia(video, { paused: !playing });
  if (playing) {
    fireEvent.play(video);
  } else {
    fireEvent.pause(video);
  }
}

/**
 * Replaces `play` and `pause`, which jsdom does not implement.
 *
 * @returns The two spies.
 */
function stubPlayback() {
  return {
    play: vi
      .spyOn(HTMLMediaElement.prototype, "play")
      .mockImplementation(() => Promise.resolve()),
    pause: vi
      .spyOn(HTMLMediaElement.prototype, "pause")
      .mockImplementation(() => undefined),
  };
}

/**
 * Renders the player for a movie paused at 0 of 5400 s, at half volume, with
 * the duration and volume already announced by their media events.
 *
 * @param props - Props over the defaults.
 * @returns The `render` result, the video and the player's root.
 */
function renderPlayer(props: Partial<PlayerProps> = {}) {
  const result = render(
    <Player
      title="The Third Man"
      streamUrl={STREAM_URL}
      context={MOVIE_CONTEXT}
      {...props}
    />,
  );
  const video = onlyVideo(result.container);
  stubMedia(video, {
    currentTime: 0,
    duration: 5400,
    volume: 0.5,
    muted: false,
    paused: true,
  });
  fireEvent.durationChange(video);
  fireEvent.volumeChange(video);
  return { ...result, video, root: playerRoot(result.container) };
}

/**
 * Returns the player's root `div.player`, failing the test if there is not
 * exactly one.
 *
 * @param container - The element `render` mounted into.
 * @returns The root.
 */
function playerRoot(container: HTMLElement): HTMLElement {
  const roots = container.querySelectorAll<HTMLElement>("div.player");
  expect(roots.length).toBe(1);
  const root = roots[0];
  if (root === undefined) {
    throw new Error("expected a div.player");
  }
  return root;
}

/**
 * Returns the overlay inside `root`.
 *
 * @param root - The player's root.
 * @returns The `.player-overlay` element.
 */
function overlayOf(root: HTMLElement): HTMLElement {
  const overlay = root.querySelector<HTMLElement>(".player-overlay");
  if (overlay === null) {
    throw new Error("expected a .player-overlay inside div.player");
  }
  return overlay;
}

/**
 * Whether the overlay is hidden.
 *
 * @param root - The player's root.
 * @returns True when the overlay carries `player-overlay--hidden`.
 */
function overlayHidden(root: HTMLElement): boolean {
  return overlayOf(root).classList.contains("player-overlay--hidden");
}

/**
 * Returns the player's announcer: the visually hidden `status` inside it.
 *
 * @param root - The player's root.
 * @returns The announcer.
 */
function announcer(root: HTMLElement): HTMLElement {
  const status = root.querySelector<HTMLElement>(
    "[role=status].visually-hidden",
  );
  if (status === null) {
    throw new Error("expected a visually hidden status inside div.player");
  }
  return status;
}

/**
 * Returns the text of one of the overlay's time read-outs.
 *
 * @param root - The player's root.
 * @param part - `elapsed` or `remaining`.
 * @returns Its `textContent`.
 */
function clock(root: HTMLElement, part: "elapsed" | "remaining"): string {
  return root.querySelector(`.player-overlay__${part}`)?.textContent ?? "";
}

/**
 * Presses `key` on the page, as a keydown from the body.
 *
 * @param key - The key's `key` value.
 * @param init - Modifiers and the like.
 * @returns The `fireEvent` result: false when the player prevented the default.
 */
function press(key: string, init: KeyboardEventInit = {}): boolean {
  return fireEvent.keyDown(document.body, { key, ...init });
}

/**
 * Returns the button with the given accessible name.
 *
 * @param name - The button's name.
 * @returns The button.
 */
function button(name: string): HTMLElement {
  return screen.getByRole("button", { name });
}

/**
 * Returns the slider with the given accessible name.
 *
 * @param name - `Seek` or `Volume`.
 * @returns The range input.
 */
function slider(name: string): HTMLInputElement {
  return screen.getByRole<HTMLInputElement>("slider", { name });
}

/** Subtitle tracks for the C key: one not converted yet, then English and German. */
const C_KEY_TRACKS: SubtitleTrack[] = [
  {
    source: "embedded",
    language: "fr",
    default: false,
    forced: false,
    hearingImpaired: false,
  },
  {
    source: "embedded",
    id: "sb_en",
    language: "en",
    default: true,
    forced: false,
    hearingImpaired: false,
  },
  {
    source: "sidecar",
    id: "sb_de",
    language: "de",
    default: false,
    forced: false,
    hearingImpaired: false,
  },
];

/**
 * The subtitles prop over {@link C_KEY_TRACKS}, nothing loaded.
 *
 * @param selected - The chosen position, or null for off.
 * @param onSelect - Receives the player's choice.
 * @returns The prop.
 */
function cKeySubtitles(
  selected: number | null,
  onSelect: (position: number | null) => void,
) {
  return { tracks: C_KEY_TRACKS, selected, onSelect, src: null, failed: false };
}

afterEach(() => {
  window.location.hash = "";
});

describe("Player overlay", () => {
  it("is one root holding the video and the overlay, headed by the title and leading home without a context", () => {
    // Asserts: div.player holds the video and .player-overlay; h2 text; the Back link's href.
    const { container } = render(
      <Player title="<b>Film</b>" streamUrl={STREAM_URL} />,
    );

    const root = playerRoot(container);
    expect(root.contains(onlyVideo(container))).toBe(true);
    expect(root.querySelectorAll(".player-overlay").length).toBe(1);
    expect(screen.getByRole("heading", { level: 2 }).textContent).toBe(
      "<b>Film</b>",
    );
    expect(
      screen.getByRole("link", { name: "Back" }).getAttribute("href"),
    ).toBe("#/");
  });

  it("heads the overlay with the context and leads back to its route", () => {
    // Asserts: the h2 text for an episode context; the Back link's href.
    render(
      <Player
        title="Inspector Morse: The Wench Is Dead"
        streamUrl={STREAM_URL}
        context={EPISODE_CONTEXT}
      />,
    );

    expect(screen.getByRole("heading", { level: 2 }).textContent).toBe(
      "Inspector Morse · S4:E1 · The Wench Is Dead",
    );
    expect(
      screen.getByRole("link", { name: "Back" }).getAttribute("href"),
    ).toBe("#/title/series/series-1");
  });

  it("reads an unknown duration as zero before metadata", () => {
    // Asserts: the Seek slider's max; the elapsed text, for jsdom's NaN duration.
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} />,
    );

    expect(slider("Seek").max).toBe("0");
    expect(clock(playerRoot(container), "elapsed")).toBe("0:00");
  });

  it("follows the media events", () => {
    // Asserts: Play/Pause button; elapsed; Seek max and remaining; buffered width; Volume valuetext and Mute/Unmute.
    // The loadedmetadata below plays (#53), and jsdom implements no play().
    stubPlayback();
    const { video, root } = renderPlayer();
    expect(button("Play")).toBeDefined();

    setPlaying(video, true);
    expect(button("Pause")).toBeDefined();
    setPlaying(video, false);
    expect(button("Play")).toBeDefined();

    stubMedia(video, { currentTime: 65 });
    fireEvent.timeUpdate(video);
    expect(clock(root, "elapsed")).toBe("1:05");
    expect(slider("Seek").max).toBe("5400");
    expect(clock(root, "remaining")).toBe("-1:28:55");

    stubMedia(video, {
      buffered: { length: 1, start: () => 0, end: () => 1350 },
    });
    fireEvent.progress(video);
    expect(
      root.querySelector<HTMLElement>(".player-overlay__buffered")?.style.width,
    ).toBe("25%");

    stubMedia(video, { duration: 90 });
    fireEvent.loadedMetadata(video);
    expect(slider("Seek").max).toBe("90");

    stubMedia(video, { volume: 0.25, muted: false });
    fireEvent.volumeChange(video);
    expect(slider("Volume").getAttribute("aria-valuetext")).toBe("25%");
    expect(button("Mute")).toBeDefined();

    stubMedia(video, { muted: true });
    fireEvent.volumeChange(video);
    expect(slider("Volume").getAttribute("aria-valuetext")).toBe("0%");
    expect(button("Unmute")).toBeDefined();
  });

  it("plays a paused video and pauses a playing one", () => {
    // Asserts: play and pause call counts.
    const { play, pause } = stubPlayback();
    const { video } = renderPlayer();

    fireEvent.click(button("Play"));
    expect(play).toHaveBeenCalledTimes(1);
    expect(pause).not.toHaveBeenCalled();

    setPlaying(video, true);
    fireEvent.click(button("Pause"));
    expect(pause).toHaveBeenCalledTimes(1);
    expect(play).toHaveBeenCalledTimes(1);
  });

  it("skips ten seconds either way, within the film", () => {
    // Asserts: video.currentTime after each skip, and at both ends.
    const { video } = renderPlayer();
    stubMedia(video, { currentTime: 100 });
    fireEvent.timeUpdate(video);

    fireEvent.click(button("Forward 10 seconds"));
    expect(video.currentTime).toBe(110);
    fireEvent.timeUpdate(video);
    fireEvent.click(button("Back 10 seconds"));
    expect(video.currentTime).toBe(100);

    stubMedia(video, { currentTime: 5395 });
    fireEvent.timeUpdate(video);
    fireEvent.click(button("Forward 10 seconds"));
    expect(video.currentTime).toBe(5400);

    stubMedia(video, { currentTime: 4 });
    fireEvent.timeUpdate(video);
    fireEvent.click(button("Back 10 seconds"));
    expect(video.currentTime).toBe(0);
  });

  it("seeks where the Seek slider is moved", () => {
    // Asserts: video.currentTime after a change.
    const { video } = renderPlayer();

    fireEvent.change(slider("Seek"), { target: { value: "300" } });

    expect(video.currentTime).toBe(300);
  });

  it("sets the level from the Volume slider and unmutes", () => {
    // Asserts: video.volume and video.muted after a change.
    const { video } = renderPlayer();
    stubMedia(video, { muted: true });
    fireEvent.volumeChange(video);

    fireEvent.change(slider("Volume"), { target: { value: "0.25" } });

    expect(video.volume).toBeCloseTo(0.25, 5);
    expect(video.muted).toBe(false);
  });

  it("toggles muted from the mute button", () => {
    // Asserts: video.muted after each press.
    const { video } = renderPlayer();

    fireEvent.click(button("Mute"));
    expect(video.muted).toBe(true);
    fireEvent.volumeChange(video);

    fireEvent.click(button("Unmute"));
    expect(video.muted).toBe(false);
  });
});

describe("Player full screen", () => {
  it("puts the document element in full screen and leaves through the document", () => {
    // Asserts: requestFullscreen calls and the element called on; exitFullscreen calls; button names after each fullscreenchange.
    const { request, exit, setFullscreenElement } = stubElementFullscreen();
    renderPlayer();

    fireEvent.click(button("Full screen"));
    expect(request).toHaveBeenCalledTimes(1);
    expect(request.mock.contexts[0]).toBe(document.documentElement);

    setFullscreenElement(document.documentElement);
    fireEvent.click(button("Exit full screen"));
    expect(exit).toHaveBeenCalledTimes(1);
    expect(request).toHaveBeenCalledTimes(1);

    setFullscreenElement(null);
    expect(button("Full screen")).toBeDefined();
  });

  it("hands over to Safari's own player where only the video can go full screen", () => {
    // Asserts: webkitEnterFullscreen calls and the element called on.
    const enter = stubVideoFullscreen();
    const { video } = renderPlayer();

    fireEvent.click(button("Full screen"));

    expect(enter).toHaveBeenCalledTimes(1);
    expect(enter.mock.contexts[0]).toBe(video);
  });

  it("offers no full-screen button where neither is available", () => {
    // Asserts: the buttons named Full screen and Exit full screen are absent.
    renderPlayer();

    expect(screen.queryByRole("button", { name: "Full screen" })).toBeNull();
    expect(
      screen.queryByRole("button", { name: "Exit full screen" }),
    ).toBeNull();
  });
});

describe("Player full screen on play", () => {
  it("puts the document element in full screen as the first play starts the video", () => {
    // Asserts: requestFullscreen's call count and the element called on; play's call count.
    const { request } = stubElementFullscreen();
    const { play } = stubPlayback();
    renderPlayer({ fullscreenOnPlay: true });

    fireEvent.click(button("Play"));

    expect(request).toHaveBeenCalledTimes(1);
    expect(request.mock.contexts[0]).toBe(document.documentElement);
    expect(play).toHaveBeenCalledTimes(1);
  });

  it("hands the video to Safari's own player on the first play on an iPhone", () => {
    // Asserts: webkitEnterFullscreen's call count and the element called on; play's call count.
    const enter = stubVideoFullscreen();
    const { play } = stubPlayback();
    const { video } = renderPlayer({ fullscreenOnPlay: true });

    fireEvent.click(button("Play"));

    expect(enter).toHaveBeenCalledTimes(1);
    expect(enter.mock.contexts[0]).toBe(video);
    expect(play).toHaveBeenCalledTimes(1);
  });

  it("still plays when Safari refuses its player before the metadata is in", () => {
    // Asserts: no throw from the click; play's and webkitEnterFullscreen's call counts.
    const enter = stubVideoFullscreen();
    enter.mockImplementation(() => {
      // What Safari throws when the video has no metadata yet.
      throw new DOMException("not ready", "InvalidStateError");
    });
    const { play } = stubPlayback();
    renderPlayer({ fullscreenOnPlay: true });

    expect(() => fireEvent.click(button("Play"))).not.toThrow();

    expect(play).toHaveBeenCalledTimes(1);
    expect(enter).toHaveBeenCalledTimes(1);
  });

  it("asks only once, not after a pause nor after leaving full screen", () => {
    // Asserts: requestFullscreen's call count after each later play; play's call count.
    const { request, setFullscreenElement } = stubElementFullscreen();
    const { play } = stubPlayback();
    const { video } = renderPlayer({ fullscreenOnPlay: true });

    fireEvent.click(button("Play"));
    expect(request).toHaveBeenCalledTimes(1);
    setFullscreenElement(document.documentElement);
    setPlaying(video, true);

    fireEvent.click(button("Pause"));
    setPlaying(video, false);
    fireEvent.click(button("Play"));
    expect(request).toHaveBeenCalledTimes(1);

    setPlaying(video, true);
    setFullscreenElement(null);
    fireEvent.click(button("Pause"));
    setPlaying(video, false);
    fireEvent.click(button("Play"));
    expect(request).toHaveBeenCalledTimes(1);
    expect(play).toHaveBeenCalledTimes(3);
  });

  it("asks for nothing when the document element is already in full screen", () => {
    // Asserts: requestFullscreen's and exitFullscreen's call counts (none); play's call count.
    const { request, exit, setFullscreenElement } = stubElementFullscreen();
    const { play } = stubPlayback();
    renderPlayer({ fullscreenOnPlay: true });
    setFullscreenElement(document.documentElement);

    fireEvent.click(button("Play"));

    expect(request).not.toHaveBeenCalled();
    expect(exit).not.toHaveBeenCalled();
    expect(play).toHaveBeenCalledTimes(1);
  });

  it.each([
    { browserKind: "element full screen", element: true },
    { browserKind: "only Safari's player", element: false },
  ])(
    "never asks with fullscreenOnPlay false, with $browserKind",
    ({ element }) => {
      // Asserts: requestFullscreen's and webkitEnterFullscreen's call counts (none); play's call count.
      const { request } = stubElementFullscreen({ request: element });
      const enter = element ? vi.fn() : stubVideoFullscreen();
      const { play } = stubPlayback();
      renderPlayer({ fullscreenOnPlay: false });

      fireEvent.click(button("Play"));

      expect(request).not.toHaveBeenCalled();
      expect(enter).not.toHaveBeenCalled();
      expect(play).toHaveBeenCalledTimes(1);
    },
  );

  it("swallows a refused request and still plays", async () => {
    // Asserts: no unhandled rejection; requestFullscreen's and play's call counts.
    const { request } = stubElementFullscreen();
    request.mockImplementation(() =>
      Promise.reject(new TypeError("fullscreen refused")),
    );
    const { play } = stubPlayback();
    renderPlayer({ fullscreenOnPlay: true });

    fireEvent.click(button("Play"));
    await flush();

    expect(request).toHaveBeenCalledTimes(1);
    expect(play).toHaveBeenCalledTimes(1);
  });

  it("asks by default on a touch device", () => {
    // Asserts: requestFullscreen's call count on a touch device with no prop.
    stubDevice("touch");
    const { request } = stubElementFullscreen();
    stubPlayback();
    renderPlayer();

    fireEvent.click(button("Play"));

    expect(request).toHaveBeenCalledTimes(1);
  });

  it.each([
    { device: "on a desktop", stubsDesktop: true },
    { device: "with no matchMedia", stubsDesktop: false },
  ])("does not ask by default $device", ({ stubsDesktop }) => {
    // Asserts: requestFullscreen's call count (none) and play's (1) with no prop.
    // The other row stubs nothing: jsdom has no matchMedia and no touch platform.
    if (stubsDesktop) {
      stubDevice("desktop");
    }
    const { request } = stubElementFullscreen();
    const { play } = stubPlayback();
    renderPlayer();

    fireEvent.click(button("Play"));

    expect(request).not.toHaveBeenCalled();
    expect(play).toHaveBeenCalledTimes(1);
  });
});

describe("Player leaving full screen on a phone or tablet", () => {
  it("hands the Back route to onLeave when the document element leaves full screen", () => {
    // Asserts: onLeave's calls and argument after the document element enters and leaves full screen.
    const { setFullscreenElement } = stubElementFullscreen();
    const onLeave = vi.fn<(href: string) => void>();
    renderPlayer({ fullscreenOnPlay: true, onLeave });

    setFullscreenElement(document.documentElement);
    expect(onLeave).not.toHaveBeenCalled();
    setFullscreenElement(null);

    expect(onLeave).toHaveBeenCalledTimes(1);
    expect(onLeave).toHaveBeenCalledWith("#/title/movie/42");
  });

  it("hands the Back route to onLeave when Safari's player closes on an iPhone", () => {
    // Asserts: onLeave's calls and argument after webkitendfullscreen on the video.
    stubVideoFullscreen();
    const onLeave = vi.fn<(href: string) => void>();
    const { video } = renderPlayer({ fullscreenOnPlay: true, onLeave });

    fireEvent(video, new Event("webkitendfullscreen"));

    expect(onLeave).toHaveBeenCalledTimes(1);
    expect(onLeave).toHaveBeenCalledWith("#/title/movie/42");
  });

  it("stays with fullscreenOnPlay false, whichever full screen is left", () => {
    // Asserts: onLeave's call count (none) after an element exit and after webkitendfullscreen.
    stubVideoFullscreen();
    const { setFullscreenElement } = stubElementFullscreen();
    const onLeave = vi.fn<(href: string) => void>();
    const { video } = renderPlayer({ fullscreenOnPlay: false, onLeave });

    setFullscreenElement(document.documentElement);
    setFullscreenElement(null);
    fireEvent(video, new Event("webkitendfullscreen"));

    expect(onLeave).not.toHaveBeenCalled();
  });

  it("stays when a fullscreenchange comes without the document element ever in full screen", () => {
    // Asserts: onLeave's call count (none).
    const { setFullscreenElement } = stubElementFullscreen();
    const onLeave = vi.fn<(href: string) => void>();
    renderPlayer({ fullscreenOnPlay: true, onLeave });

    setFullscreenElement(null);

    expect(onLeave).not.toHaveBeenCalled();
  });

  it("stays once the video has ended, so the Up next card can show", () => {
    // Asserts: onLeave's call count (none) after webkitendfullscreen and after an element exit, with ended true.
    stubVideoFullscreen();
    const { setFullscreenElement } = stubElementFullscreen();
    const onLeave = vi.fn<(href: string) => void>();
    const { video } = renderPlayer({ fullscreenOnPlay: true, onLeave });
    // At the end iOS closes its own player; the player must stay for Up next.
    stubMedia(video, { ended: true });

    fireEvent(video, new Event("webkitendfullscreen"));
    setFullscreenElement(document.documentElement);
    setFullscreenElement(null);

    expect(onLeave).not.toHaveBeenCalled();
  });

  it("leaves the player once when Escape leaves full screen", () => {
    // Asserts: exitFullscreen's call count after Escape; onLeave's calls and argument before and after the fullscreenchange to none.
    const { exit, setFullscreenElement } = stubElementFullscreen();
    const onLeave = vi.fn<(href: string) => void>();
    renderPlayer({ fullscreenOnPlay: true, onLeave });
    setFullscreenElement(document.documentElement);

    press("Escape");
    expect(exit).toHaveBeenCalledTimes(1);
    expect(onLeave).not.toHaveBeenCalled();

    setFullscreenElement(null);

    expect(onLeave).toHaveBeenCalledTimes(1);
    expect(onLeave).toHaveBeenCalledWith("#/title/movie/42");
  });

  it("leaves once when Back is pressed in full screen and the exit follows", () => {
    // Asserts: onLeave's call count after Back, then after the browser's late fullscreenchange to none.
    const { setFullscreenElement } = stubElementFullscreen();
    const onLeave = vi.fn<(href: string) => void>();
    renderPlayer({ fullscreenOnPlay: true, onLeave });
    setFullscreenElement(document.documentElement);

    fireEvent.click(screen.getByRole("link", { name: "Back" }));
    expect(onLeave).toHaveBeenCalledTimes(1);
    // The app ends full screen with the route change, after the fact.
    setFullscreenElement(null);

    expect(onLeave).toHaveBeenCalledTimes(1);
  });

  it("stays on the next episode when the overlay's Next episode is pressed in full screen and the exit follows", () => {
    // Asserts: location.hash and onLeave's call count after the click, then after the browser's late fullscreenchange to none.
    const { setFullscreenElement } = stubElementFullscreen();
    // The loadedmetadata below plays (#53), and jsdom implements no play().
    stubPlayback();
    window.location.hash = PLAY_HASH;
    const onLeave = vi.fn<(href: string) => void>();
    const { video } = renderPlayer({
      fullscreenOnPlay: true,
      next: NEXT,
      onLeave,
    });
    fireEvent.loadedMetadata(video);
    // Well before the Up next window, so the link skips rather than hands over.
    moveTo(video, 600);
    setFullscreenElement(document.documentElement);

    fireEvent.click(screen.getByRole("link", { name: "Next episode" }));
    expect(window.location.hash).toBe(NEXT.href);
    expect(onLeave).not.toHaveBeenCalled();
    // A full screen that ends after the hand-over, by whatever means.
    setFullscreenElement(null);

    expect(window.location.hash).toBe(NEXT.href);
    expect(onLeave).not.toHaveBeenCalled();
  });

  it("stays on the next episode when the Up next card's Play now is pressed in full screen and the exit follows", () => {
    // Asserts: location.hash and onLeave's call count after the click, then after the browser's late fullscreenchange to none.
    const { setFullscreenElement } = stubElementFullscreen();
    // The loadedmetadata below plays (#53), and jsdom implements no play().
    stubPlayback();
    window.location.hash = PLAY_HASH;
    const onLeave = vi.fn<(href: string) => void>();
    const { video } = renderPlayer({
      fullscreenOnPlay: true,
      next: NEXT,
      onLeave,
    });
    fireEvent.loadedMetadata(video);
    moveTo(video, SAMPLE_DURATION - 10);
    setFullscreenElement(document.documentElement);

    fireEvent.click(screen.getByRole("link", { name: "Play now" }));
    expect(window.location.hash).toBe(NEXT.href);
    expect(onLeave).not.toHaveBeenCalled();
    // A full screen that ends after the hand-over, by whatever means.
    setFullscreenElement(null);

    expect(window.location.hash).toBe(NEXT.href);
    expect(onLeave).not.toHaveBeenCalled();
  });
});

describe("Player keyboard shortcuts", () => {
  it("toggles playback on Space and K", () => {
    // Asserts: play and pause call counts; fireEvent return value.
    const { play, pause } = stubPlayback();
    const { video } = renderPlayer();

    expect(press(" ")).toBe(false);
    expect(play).toHaveBeenCalledTimes(1);

    setPlaying(video, true);
    expect(press("k")).toBe(false);
    expect(pause).toHaveBeenCalledTimes(1);
    expect(play).toHaveBeenCalledTimes(1);
  });

  it("seeks ten seconds on the arrows, within the film", () => {
    // Asserts: video.currentTime after each arrow; fireEvent return value.
    const { video } = renderPlayer();
    stubMedia(video, { currentTime: 100 });
    fireEvent.timeUpdate(video);

    expect(press("ArrowRight")).toBe(false);
    expect(video.currentTime).toBe(110);
    fireEvent.timeUpdate(video);
    expect(press("ArrowLeft")).toBe(false);
    expect(video.currentTime).toBe(100);

    stubMedia(video, { currentTime: 5395 });
    fireEvent.timeUpdate(video);
    press("ArrowRight");
    expect(video.currentTime).toBe(5400);
  });

  it("steps the volume a tenth on the arrows, within 0 and 1", () => {
    // Asserts: video.volume after each arrow; fireEvent return value.
    const { video } = renderPlayer();

    expect(press("ArrowUp")).toBe(false);
    expect(video.volume).toBeCloseTo(0.6, 5);
    fireEvent.volumeChange(video);
    expect(press("ArrowDown")).toBe(false);
    expect(video.volume).toBeCloseTo(0.5, 5);

    stubMedia(video, { volume: 0.95 });
    fireEvent.volumeChange(video);
    press("ArrowUp");
    expect(video.volume).toBe(1);

    stubMedia(video, { volume: 0.05 });
    fireEvent.volumeChange(video);
    press("ArrowDown");
    expect(video.volume).toBe(0);
  });

  it("toggles muted on M and full screen on F", () => {
    // Asserts: video.muted after each M; requestFullscreen call count after F; fireEvent return values.
    const { request } = stubElementFullscreen();
    const { video } = renderPlayer();

    expect(press("m")).toBe(false);
    expect(video.muted).toBe(true);
    fireEvent.volumeChange(video);
    press("M");
    expect(video.muted).toBe(false);

    expect(press("f")).toBe(false);
    expect(request).toHaveBeenCalledTimes(1);
  });

  it("turns subtitles off on C and announces it", () => {
    // Asserts: onSelect's calls and argument; the announcer's text.
    const onSelect = vi.fn<(position: number | null) => void>();
    const { root } = renderPlayer({ subtitles: cKeySubtitles(1, onSelect) });

    press("c");

    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onSelect).toHaveBeenCalledWith(null);
    expect(announcer(root).textContent).toBe("Subtitles off");
  });

  it("turns subtitles on to the first selectable track on C when none was chosen, and announces it", () => {
    // Asserts: onSelect's calls and argument; the announcer's text.
    const onSelect = vi.fn<(position: number | null) => void>();
    const { root } = renderPlayer({
      subtitles: cKeySubtitles(null, onSelect),
    });

    press("C");

    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onSelect).toHaveBeenCalledWith(1);
    expect(announcer(root).textContent).toBe("Subtitles on");
  });

  it("turns subtitles back on to the track last chosen in this player", () => {
    // Asserts: onSelect's argument after the menu choice, after C off and after C on.
    const onSelect = vi.fn<(position: number | null) => void>();
    const { rerender } = renderPlayer({
      subtitles: cKeySubtitles(null, onSelect),
    });
    openPanel();
    fireEvent.change(screen.getByRole("combobox", { name: "Subtitles" }), {
      target: { value: "2" },
    });
    expect(onSelect).toHaveBeenLastCalledWith(2);

    rerender(
      <Player
        title="The Third Man"
        streamUrl={STREAM_URL}
        context={MOVIE_CONTEXT}
        subtitles={cKeySubtitles(2, onSelect)}
      />,
    );
    press("c");
    expect(onSelect).toHaveBeenLastCalledWith(null);

    rerender(
      <Player
        title="The Third Man"
        streamUrl={STREAM_URL}
        context={MOVIE_CONTEXT}
        subtitles={cKeySubtitles(null, onSelect)}
      />,
    );
    press("c");
    expect(onSelect).toHaveBeenLastCalledWith(2);
    expect(onSelect).toHaveBeenCalledTimes(3);
  });

  it("does nothing on C without subtitles or without a selectable track", () => {
    // Asserts: no throw; onSelect's call count.
    renderPlayer();
    expect(() => press("c")).not.toThrow();
    cleanup();

    const onSelect = vi.fn<(position: number | null) => void>();
    renderPlayer({
      subtitles: {
        tracks: [C_KEY_TRACKS[0] as SubtitleTrack],
        selected: null,
        onSelect,
        src: null,
        failed: false,
      },
    });
    press("c");
    expect(onSelect).not.toHaveBeenCalled();
  });

  it("closes the open panel on Escape and stays", () => {
    // Asserts: the group named Audio & subtitles; location.hash.
    window.location.hash = PLAY_HASH;
    renderPlayer({ subtitles: cKeySubtitles(1, vi.fn()) });
    openPanel();
    expect(screen.getByRole("group", { name: PANEL })).toBeDefined();

    press("Escape");

    expect(screen.queryByRole("group", { name: PANEL })).toBeNull();
    expect(window.location.hash).toBe(PLAY_HASH);
  });

  it("leaves full screen on Escape and stays", () => {
    // Asserts: exitFullscreen call count; location.hash.
    window.location.hash = PLAY_HASH;
    const { exit, setFullscreenElement } = stubElementFullscreen();
    renderPlayer();
    setFullscreenElement(document.documentElement);

    press("Escape");

    expect(exit).toHaveBeenCalledTimes(1);
    expect(window.location.hash).toBe(PLAY_HASH);
  });

  it("goes back to the title's route on Escape, even from a slider", () => {
    // Asserts: location.hash after Escape on the page and from the Seek slider.
    window.location.hash = PLAY_HASH;
    renderPlayer();

    expect(press("Escape")).toBe(false);
    expect(window.location.hash).toBe("#/title/movie/42");

    window.location.hash = PLAY_HASH;
    fireEvent.keyDown(slider("Seek"), { key: "Escape" });
    expect(window.location.hash).toBe("#/title/movie/42");
  });

  it("leaves keys typed into an input, a select or a textarea alone", () => {
    // Asserts: video.currentTime and play call count per target; fireEvent return values.
    const { play } = stubPlayback();
    const { video } = renderPlayer({
      subtitles: cKeySubtitles(1, vi.fn()),
    });
    stubMedia(video, { currentTime: 100 });
    fireEvent.timeUpdate(video);

    expect(fireEvent.keyDown(slider("Seek"), { key: "ArrowRight" })).toBe(true);
    expect(video.currentTime).toBe(100);

    openPanel();
    const select = screen.getByRole("combobox", { name: "Subtitles" });
    expect(fireEvent.keyDown(select, { key: " " })).toBe(true);

    const textarea = document.createElement("textarea");
    document.body.append(textarea);
    try {
      expect(fireEvent.keyDown(textarea, { key: "k" })).toBe(true);
    } finally {
      textarea.remove();
    }
    expect(play).not.toHaveBeenCalled();
  });

  it("leaves Space on a button to its own activation, but toggles play from a link and takes other keys on a button", () => {
    // Asserts: play call count and fireEvent return value for Space on a button, then on a link; currentTime after ArrowRight on a button.
    const { play } = stubPlayback();
    const { video } = renderPlayer();
    stubMedia(video, { currentTime: 100 });
    fireEvent.timeUpdate(video);

    expect(fireEvent.keyDown(button("Play"), { key: " " })).toBe(true);
    expect(play).not.toHaveBeenCalled();

    expect(
      fireEvent.keyDown(screen.getByRole("link", { name: "Back" }), {
        key: " ",
      }),
    ).toBe(false);
    expect(play).toHaveBeenCalledTimes(1);

    expect(fireEvent.keyDown(button("Play"), { key: "ArrowRight" })).toBe(
      false,
    );
    expect(video.currentTime).toBe(110);
  });

  it("leaves modified and unmapped keys to the browser", () => {
    // Asserts: video.currentTime and play call count; fireEvent return values.
    const { play } = stubPlayback();
    const { video } = renderPlayer();
    stubMedia(video, { currentTime: 100 });
    fireEvent.timeUpdate(video);

    expect(press("ArrowRight", { ctrlKey: true })).toBe(true);
    expect(press(" ", { metaKey: true })).toBe(true);
    expect(press("Enter")).toBe(true);

    expect(video.currentTime).toBe(100);
    expect(play).not.toHaveBeenCalled();
  });
});

describe("Player auto-hide", () => {
  beforeEach(() => {
    vi.useFakeTimers({
      toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
    });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  /**
   * Moves the fake clock on inside `act`.
   *
   * @param ms - How far.
   */
  function advance(ms: number): void {
    act(() => {
      vi.advanceTimersByTime(ms);
    });
  }

  it("hides the controls three seconds after playback starts, and shows them again on input", () => {
    // Asserts: player-overlay--hidden and player--idle at 2999 and 3000 ms, after pointermove, pointerdown and a keydown.
    const { video, root } = renderPlayer();
    setPlaying(video, true);

    advance(2999);
    expect(overlayHidden(root)).toBe(false);
    expect(root.classList.contains("player--idle")).toBe(false);
    advance(1);
    expect(overlayHidden(root)).toBe(true);
    expect(root.classList.contains("player--idle")).toBe(true);

    fireEvent.pointerMove(root);
    expect(overlayHidden(root)).toBe(false);
    expect(root.classList.contains("player--idle")).toBe(false);

    advance(3000);
    expect(overlayHidden(root)).toBe(true);
    fireEvent.pointerDown(root);
    expect(overlayHidden(root)).toBe(false);

    advance(3000);
    expect(overlayHidden(root)).toBe(true);
    press("a");
    expect(overlayHidden(root)).toBe(false);
  });

  it("never hides the controls while paused, and shows them at once on a pause", () => {
    // Asserts: player-overlay--hidden while paused, and right after a pause event.
    const { video, root } = renderPlayer();

    advance(10_000);
    expect(overlayHidden(root)).toBe(false);

    setPlaying(video, true);
    advance(3000);
    expect(overlayHidden(root)).toBe(true);
    setPlaying(video, false);
    expect(overlayHidden(root)).toBe(false);
    advance(10_000);
    expect(overlayHidden(root)).toBe(false);
  });

  it("never hides the controls while the panel is open", () => {
    // Asserts: player-overlay--hidden after ten seconds of playback with the panel open.
    const { video, root } = renderPlayer({
      subtitles: cKeySubtitles(1, vi.fn()),
    });
    setPlaying(video, true);
    openPanel();

    advance(10_000);

    expect(overlayHidden(root)).toBe(false);
  });
});

describe("Player announcements", () => {
  it("announces each action through one persistent, visually hidden status", () => {
    // Asserts: status count in the player and its class before any action; its text after play, pause, mute, unmute and a volume step.
    stubPlayback();
    const { video, root } = renderPlayer();
    const statuses = root.querySelectorAll("[role=status]");
    expect(statuses.length).toBe(1);
    const status = announcer(root);
    expect(status.textContent).toBe("");

    fireEvent.click(button("Play"));
    setPlaying(video, true);
    expect(status.textContent).toBe("Playing");

    fireEvent.click(button("Pause"));
    setPlaying(video, false);
    expect(status.textContent).toBe("Paused");

    fireEvent.click(button("Mute"));
    fireEvent.volumeChange(video);
    expect(status.textContent).toBe("Muted");

    fireEvent.click(button("Unmute"));
    fireEvent.volumeChange(video);
    expect(status.textContent).toBe("Unmuted");

    press("ArrowUp");
    fireEvent.volumeChange(video);
    expect(status.textContent).toBe("Volume 60%");

    expect(announcer(root)).toBe(status);
  });
});

describe("Player panel", () => {
  beforeEach(() => {
    // The first loadedmetadata plays (#53), and jsdom implements no play().
    stubPlayback();
  });

  it("offers the panel with subtitle tracks, and not without any", () => {
    // Asserts: the button named Audio & subtitles with one track, with none, and with an empty list.
    renderPlayer({ subtitles: cKeySubtitles(1, vi.fn()) });
    expect(screen.getByRole("button", { name: PANEL })).toBeDefined();
    cleanup();

    renderPlayer();
    expect(screen.queryByRole("button", { name: PANEL })).toBeNull();
    cleanup();

    renderPlayer({
      subtitles: {
        tracks: [],
        selected: null,
        onSelect: vi.fn(),
        src: null,
        failed: false,
      },
    });
    expect(screen.queryByRole("button", { name: PANEL })).toBeNull();
  });

  it("offers the panel once an aligned audio list of two tracks loads, with the Audio menu inside", () => {
    // Asserts: the panel button before and after loadedmetadata; the Audio combobox inside the opened group.
    const { video } = renderPlayer({
      audio: { tracks: AUDIO_TRACKS, selected: 0, onSelect: vi.fn() },
    });
    expect(screen.queryByRole("button", { name: PANEL })).toBeNull();

    stubAudioTracks(video, browserList(2));
    fireEvent.loadedMetadata(video);
    fireEvent.click(screen.getByRole("button", { name: PANEL }));

    const group = screen.getByRole("group", { name: PANEL });
    expect(
      within(group).getByRole("combobox", { name: "Audio" }),
    ).toBeDefined();
  });

  it("offers no panel for an aligned audio list of one track", () => {
    // Asserts: the panel button after loadedmetadata.
    const { video } = renderPlayer({
      audio: {
        tracks: AUDIO_TRACKS.slice(0, 1),
        selected: 0,
        onSelect: vi.fn(),
      },
    });

    stubAudioTracks(video, browserList(1));
    fireEvent.loadedMetadata(video);

    expect(screen.queryByRole("button", { name: PANEL })).toBeNull();
  });
});

/**
 * How often a playing video is sampled, spelled out rather than imported as
 * `PROGRESS_INTERVAL_MS` so this file still loads, and its other tests still
 * run, before `useProgressRecorder` exists.
 */
const SAMPLE_INTERVAL_MS = 10_000;

/** The duration {@link renderPlayer} gives the video, in seconds. */
const SAMPLE_DURATION = 5400;

/**
 * Builds the sample the player should emit at `positionSeconds` of
 * {@link SAMPLE_DURATION}.
 *
 * @param reason - Why it sampled.
 * @param positionSeconds - The video's position then.
 * @returns The sample.
 */
function sampleAt(
  reason: PlaybackSample["reason"],
  positionSeconds: number,
): PlaybackSample {
  return { reason, positionSeconds, durationSeconds: SAMPLE_DURATION };
}

/**
 * Moves the video's position and announces it with `timeupdate`, as a
 * playing element does.
 *
 * @param video - The element under test.
 * @param seconds - The new position.
 */
function moveTo(video: HTMLVideoElement, seconds: number): void {
  stubMedia(video, { currentTime: seconds });
  fireEvent.timeUpdate(video);
}

/**
 * Sets `document.visibilityState` and fires `visibilitychange` on the
 * document, as a browser does when the tab is hidden or shown again.
 *
 * @param state - The new visibility.
 */
function changeVisibility(state: DocumentVisibilityState): void {
  Object.defineProperty(document, "visibilityState", {
    value: state,
    configurable: true,
  });
  fireEvent(document, new Event("visibilitychange"));
}

describe("Player progress samples", () => {
  beforeEach(() => {
    vi.useFakeTimers({
      toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
    });
    // The first loadedmetadata plays (#53), and jsdom implements no play().
    stubPlayback();
  });

  afterEach(() => {
    // Drops the own property changeVisibility defined, uncovering jsdom's own.
    Reflect.deleteProperty(document, "visibilityState");
    vi.useRealTimers();
  });

  /**
   * Moves the fake clock on inside `act`.
   *
   * @param ms - How far.
   */
  function advance(ms: number): void {
    act(() => {
      vi.advanceTimersByTime(ms);
    });
  }

  /**
   * Renders the player with `onSample` and loads its metadata, paused at 0
   * of {@link SAMPLE_DURATION}.
   *
   * @param onSample - The sample callback under test.
   * @returns The `render` result, the video and the player's root.
   */
  function renderSampling(onSample: (sample: PlaybackSample) => void) {
    const rendered = renderPlayer({ onSample });
    fireEvent.loadedMetadata(rendered.video);
    return rendered;
  }

  /**
   * Every sample `onSample` received, in order.
   *
   * @param onSample - The mock.
   * @returns The samples.
   */
  function samples(
    onSample: ReturnType<typeof vi.fn<(sample: PlaybackSample) => void>>,
  ): PlaybackSample[] {
    return onSample.mock.calls.map(([sample]) => sample);
  }

  it("samples the position every ten seconds while playing", () => {
    // Asserts: onSample's samples at 9999 ms, 10 000 ms and 20 000 ms of playback.
    const onSample = vi.fn<(sample: PlaybackSample) => void>();
    const { video } = renderSampling(onSample);
    moveTo(video, 125.5);
    setPlaying(video, true);

    advance(SAMPLE_INTERVAL_MS - 1);
    expect(samples(onSample)).toEqual([]);
    advance(1);
    expect(samples(onSample)).toEqual([sampleAt("interval", 125.5)]);

    moveTo(video, 135.5);
    advance(SAMPLE_INTERVAL_MS);
    expect(samples(onSample)).toEqual([
      sampleAt("interval", 125.5),
      sampleAt("interval", 135.5),
    ]);
  });

  it("emits no interval samples while paused, before play or after a pause", () => {
    // Asserts: onSample's samples after 30 s unplayed, after a pause, and 30 s after it.
    const onSample = vi.fn<(sample: PlaybackSample) => void>();
    const { video } = renderSampling(onSample);
    moveTo(video, 60);

    advance(30_000);
    expect(samples(onSample)).toEqual([]);

    setPlaying(video, true);
    setPlaying(video, false);
    expect(samples(onSample)).toEqual([sampleAt("pause", 60)]);
    advance(30_000);
    expect(samples(onSample)).toEqual([sampleAt("pause", 60)]);
  });

  it("restarts the ten-second interval when playback resumes", () => {
    // Asserts: onSample's samples 9999 ms and 10 000 ms after a play that followed 6 s of playback and a pause.
    const onSample = vi.fn<(sample: PlaybackSample) => void>();
    const { video } = renderSampling(onSample);
    moveTo(video, 200);
    setPlaying(video, true);
    advance(6_000);
    setPlaying(video, false);
    setPlaying(video, true);

    advance(SAMPLE_INTERVAL_MS - 1);
    expect(samples(onSample)).toEqual([sampleAt("pause", 200)]);
    advance(1);
    expect(samples(onSample)).toEqual([
      sampleAt("pause", 200),
      sampleAt("interval", 200),
    ]);
  });

  it("emits one sample on pause, on seeked and on ended, and none after the end", () => {
    // Asserts: onSample's samples after each event and 30 s after ended.
    const onSample = vi.fn<(sample: PlaybackSample) => void>();
    const { video } = renderSampling(onSample);
    moveTo(video, 300);
    setPlaying(video, true);

    setPlaying(video, false);
    expect(samples(onSample)).toEqual([sampleAt("pause", 300)]);

    moveTo(video, 900);
    fireEvent.seeked(video);
    expect(samples(onSample)).toEqual([
      sampleAt("pause", 300),
      sampleAt("seeked", 900),
    ]);

    setPlaying(video, true);
    moveTo(video, SAMPLE_DURATION);
    stubMedia(video, { paused: true });
    fireEvent.ended(video);
    advance(30_000);
    expect(samples(onSample)).toEqual([
      sampleAt("pause", 300),
      sampleAt("seeked", 900),
      sampleAt("ended", SAMPLE_DURATION),
    ]);
  });

  it("emits hidden when the page is hidden or left, and nothing when it becomes visible", () => {
    // Asserts: onSample's samples after visibilitychange to visible, to hidden, and after pagehide.
    const onSample = vi.fn<(sample: PlaybackSample) => void>();
    const { video } = renderSampling(onSample);
    moveTo(video, 420);

    changeVisibility("visible");
    expect(samples(onSample)).toEqual([]);

    changeVisibility("hidden");
    expect(samples(onSample)).toEqual([sampleAt("hidden", 420)]);

    moveTo(video, 430);
    fireEvent(window, new Event("pagehide"));
    expect(samples(onSample)).toEqual([
      sampleAt("hidden", 420),
      sampleAt("hidden", 430),
    ]);
  });

  it("emits unmount once when unmounted mid-playback and leaves no timer behind", () => {
    // Asserts: vi.getTimerCount() after unmount; onSample's samples after unmount and 30 s later.
    const onSample = vi.fn<(sample: PlaybackSample) => void>();
    const { video, unmount } = renderSampling(onSample);
    moveTo(video, 512);
    setPlaying(video, true);

    unmount();

    expect(vi.getTimerCount()).toBe(0);
    advance(30_000);
    expect(samples(onSample)).toEqual([sampleAt("unmount", 512)]);
  });

  it("emits nothing before metadata has loaded, unmount included", () => {
    // Asserts: onSample call count after play, pause, seeked, ended, hidden, pagehide, 30 s and unmount.
    const onSample = vi.fn<(sample: PlaybackSample) => void>();
    const { container, unmount } = render(
      <Player title="Film" streamUrl={STREAM_URL} onSample={onSample} />,
    );
    const video = onlyVideo(container);
    // jsdom keeps duration NaN, and no loadedmetadata is fired.
    moveTo(video, 50);

    setPlaying(video, true);
    advance(30_000);
    setPlaying(video, false);
    fireEvent.seeked(video);
    fireEvent.ended(video);
    changeVisibility("hidden");
    fireEvent(window, new Event("pagehide"));
    unmount();

    expect(onSample).not.toHaveBeenCalled();
  });

  it("plays, pauses, ends, hides and unmounts without onSample, leaving no timer", () => {
    // Asserts: no throw across the events; vi.getTimerCount() after unmount.
    const { video, unmount } = renderPlayer();
    fireEvent.loadedMetadata(video);
    moveTo(video, 100);

    setPlaying(video, true);
    advance(SAMPLE_INTERVAL_MS);
    fireEvent.seeked(video);
    setPlaying(video, false);
    fireEvent.ended(video);
    changeVisibility("hidden");
    fireEvent(window, new Event("pagehide"));
    unmount();

    expect(vi.getTimerCount()).toBe(0);
  });
});

/** The episode after the one playing, as `useNextEpisode` answers it. */
const NEXT: NextUp = {
  id: "e-22",
  title: "Last Bus to Woodstock",
  episodeLabel: "S2:E2",
  href: "#/play/episode/e-22",
  imageUrl: "/img/img-e-22",
};

describe("Player next episode", () => {
  beforeEach(() => {
    vi.useFakeTimers({
      toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
    });
    // Pinned without an event, so no `hidden` sample is taken.
    Object.defineProperty(document, "visibilityState", {
      value: "visible",
      configurable: true,
    });
    // The first loadedmetadata plays (#53), and jsdom implements no play().
    stubPlayback();
  });

  afterEach(() => {
    Reflect.deleteProperty(document, "visibilityState");
    vi.useRealTimers();
  });

  /**
   * Moves the fake clock on inside `act`.
   *
   * @param ms - How far.
   */
  function advance(ms: number): void {
    act(() => {
      vi.advanceTimersByTime(ms);
    });
  }

  /**
   * Renders the player with {@link NEXT} and loads its metadata, paused at 0
   * of {@link SAMPLE_DURATION}.
   *
   * @param props - Props over the defaults.
   * @returns The `render` result, the video and the player's root.
   */
  function renderWithNext(props: Partial<PlayerProps> = {}) {
    const rendered = renderPlayer({ next: NEXT, ...props });
    fireEvent.loadedMetadata(rendered.video);
    return rendered;
  }

  /**
   * Gives the video another length and announces it, as a fresh source does.
   *
   * @param video - The element under test.
   * @param duration - The length, in seconds.
   */
  function setDuration(video: HTMLVideoElement, duration: number): void {
    stubMedia(video, { duration });
    fireEvent.durationChange(video);
  }

  /**
   * Ends playback: the element pauses at its end and fires `ended`.
   *
   * @param video - The element under test.
   */
  function end(video: HTMLVideoElement): void {
    stubMedia(video, { paused: true });
    fireEvent.ended(video);
  }

  /**
   * The "Up next" card, or null while it is not shown.
   *
   * @returns The region named `Up next`.
   */
  function upNext(): HTMLElement | null {
    return screen.queryByRole("region", { name: "Up next" });
  }

  /**
   * The "Up next" card whether or not it is hidden, or null while none is
   * rendered. Found by its label, since a hidden element has no accessible
   * name to query by role.
   *
   * @returns The `<section>` labelled `Up next`, hidden ones included.
   */
  function anyUpNext(): HTMLElement | null {
    return document.querySelector<HTMLElement>('section[aria-label="Up next"]');
  }

  /**
   * The number the card's `Playing in {n}` shows, failing the test without a
   * card.
   *
   * @param region - The card to read; the shown card by default.
   * @returns The number, or null when the text is absent.
   */
  function countdown(region: HTMLElement | null = upNext()): number | null {
    if (region === null) {
      throw new Error("expected the Up next card");
    }
    const match = /Playing in (\d+)/.exec(region.textContent ?? "");
    return match?.[1] === undefined ? null : Number(match[1]);
  }

  /**
   * The `ended` samples `onSample` received, in order.
   *
   * @param onSample - The mock.
   * @returns The samples.
   */
  function endedSamples(
    onSample: ReturnType<typeof vi.fn<(sample: PlaybackSample) => void>>,
  ): PlaybackSample[] {
    return onSample.mock.calls
      .map(([sample]) => sample)
      .filter((sample) => sample.reason === "ended");
  }

  it("links to the next episode from the overlay only when there is one", () => {
    // Asserts: the href of the link named Next episode with next; its absence without.
    renderPlayer({ next: NEXT });
    expect(
      screen.getByRole("link", { name: "Next episode" }).getAttribute("href"),
    ).toBe(NEXT.href);
    cleanup();

    renderPlayer();
    expect(screen.queryByRole("link", { name: "Next episode" })).toBeNull();
  });

  it("shows the card twenty seconds from the end, once metadata has loaded", () => {
    // Asserts: the region at 10 s remaining before loadedmetadata, then at 21 s and 20 s remaining.
    const { video } = renderPlayer({ next: NEXT });
    moveTo(video, SAMPLE_DURATION - 10);
    expect(upNext()).toBeNull();

    moveTo(video, 0);
    fireEvent.loadedMetadata(video);
    moveTo(video, SAMPLE_DURATION - 21);
    expect(upNext()).toBeNull();

    moveTo(video, SAMPLE_DURATION - 20);
    expect(upNext()).not.toBeNull();
  });

  it("shows the card on a video of twenty seconds or less only at the end", () => {
    // Asserts: the region for a 20 s video at 0.5 s remaining and after ended; for a 21 s video at 20 s remaining.
    const { video } = renderPlayer({ next: NEXT });
    setDuration(video, 20);
    fireEvent.loadedMetadata(video);
    moveTo(video, 0.5);
    expect(upNext()).toBeNull();
    moveTo(video, 19.5);
    expect(upNext()).toBeNull();

    moveTo(video, 20);
    end(video);
    expect(upNext()).not.toBeNull();
    cleanup();

    const longer = renderPlayer({ next: NEXT });
    setDuration(longer.video, 21);
    fireEvent.loadedMetadata(longer.video);
    expect(upNext()).toBeNull();
    moveTo(longer.video, 1);
    expect(upNext()).not.toBeNull();
  });

  it("shows the card at the end of a long video, and never without next", () => {
    // Asserts: the region after ended with next; after a near-end timeupdate and ended without.
    const { video } = renderWithNext();
    stubMedia(video, { currentTime: SAMPLE_DURATION });
    end(video);
    expect(upNext()).not.toBeNull();
    cleanup();

    const without = renderPlayer();
    fireEvent.loadedMetadata(without.video);
    moveTo(without.video, SAMPLE_DURATION - 5);
    expect(upNext()).toBeNull();
    moveTo(without.video, SAMPLE_DURATION);
    end(without.video);
    expect(upNext()).toBeNull();
  });

  it("counts down while playing or ended, and not while paused", () => {
    // Asserts: the shown number after 5 s paused, 1 s after play, and 1 s after ended.
    const { video } = renderWithNext();
    moveTo(video, SAMPLE_DURATION - 15);

    advance(5_000);
    expect(countdown()).toBe(10);

    setPlaying(video, true);
    advance(1_000);
    expect(countdown()).toBe(9);

    setPlaying(video, false);
    advance(5_000);
    expect(countdown()).toBe(9);

    moveTo(video, SAMPLE_DURATION);
    end(video);
    advance(1_000);
    expect(countdown()).toBe(8);
  });

  it("hands over to the next episode when the countdown ends, recording this one as finished first", () => {
    // Asserts: the ended samples; location.hash during that sample and after.
    const hashesAtEnded: string[] = [];
    const onSample = vi.fn<(sample: PlaybackSample) => void>((sample) => {
      if (sample.reason === "ended") {
        hashesAtEnded.push(window.location.hash);
      }
    });
    const { video } = renderWithNext({ onSample });
    setPlaying(video, true);
    moveTo(video, SAMPLE_DURATION - 15);
    const hashBefore = window.location.hash;

    advance(9_999);
    expect(window.location.hash).not.toBe(NEXT.href);
    expect(endedSamples(onSample)).toEqual([]);
    advance(1);

    expect(endedSamples(onSample)).toEqual([
      sampleAt("ended", SAMPLE_DURATION - 15),
    ]);
    expect(hashesAtEnded).toEqual([hashBefore]);
    expect(window.location.hash).toBe(NEXT.href);
  });

  it("hands over on Play now the same way", () => {
    // Asserts: the ended samples; location.hash after the click.
    const onSample = vi.fn<(sample: PlaybackSample) => void>();
    const { video } = renderWithNext({ onSample });
    moveTo(video, SAMPLE_DURATION - 10);

    fireEvent.click(screen.getByRole("link", { name: "Play now" }));

    expect(endedSamples(onSample)).toEqual([
      sampleAt("ended", SAMPLE_DURATION - 10),
    ]);
    expect(window.location.hash).toBe(NEXT.href);
  });

  it("keeps a dismissed card away for this title, leaving the overlay's link", () => {
    // Asserts: the region after Watch credits, a later timeupdate, ended and 15 s more; location.hash; the Next episode link.
    const { video } = renderWithNext();
    setPlaying(video, true);
    moveTo(video, SAMPLE_DURATION - 18);
    const hashBefore = window.location.hash;

    fireEvent.click(screen.getByRole("button", { name: "Watch credits" }));
    expect(upNext()).toBeNull();

    moveTo(video, SAMPLE_DURATION - 5);
    expect(upNext()).toBeNull();

    moveTo(video, SAMPLE_DURATION);
    end(video);
    advance(15_000);
    expect(upNext()).toBeNull();
    expect(window.location.hash).toBe(hashBefore);
    expect(
      screen.getByRole("link", { name: "Next episode" }).getAttribute("href"),
    ).toBe(NEXT.href);
  });

  it("announces the card when it appears", () => {
    // Asserts: the announcer's text when the card appears and after a later timeupdate.
    const { video, root } = renderWithNext();
    moveTo(video, SAMPLE_DURATION - 25);
    expect(announcer(root).textContent).toBe("");

    moveTo(video, SAMPLE_DURATION - 20);
    expect(announcer(root).textContent).toBe("Next episode in 10 seconds.");

    moveTo(video, SAMPLE_DURATION - 19);
    expect(announcer(root).textContent).toBe("Next episode in 10 seconds.");
  });

  it("keeps counting after a seek that stays at the end, and drops the card after one back into the film", () => {
    // Asserts: the shown number 1 s after a seeked at the end; the region and location.hash after a seeked back to 100 s and 15 s more.
    const { video } = renderWithNext();
    moveTo(video, SAMPLE_DURATION);
    stubMedia(video, { ended: true });
    end(video);
    expect(countdown()).toBe(10);
    const hashBefore = window.location.hash;

    fireEvent.seeked(video);
    advance(1_000);
    expect(countdown()).toBe(9);

    stubMedia(video, { ended: false });
    moveTo(video, 100);
    fireEvent.seeked(video);
    expect(upNext()).toBeNull();

    advance(15_000);
    expect(upNext()).toBeNull();
    expect(window.location.hash).toBe(hashBefore);
  });

  it("dismisses a showing card on Escape, stopping its countdown, and stays", () => {
    // Asserts: the region after Escape, a later timeupdate, and 15 s more; the ended samples; location.hash; the Next episode link.
    window.location.hash = PLAY_HASH;
    const onSample = vi.fn<(sample: PlaybackSample) => void>();
    const { video } = renderWithNext({ onSample });
    setPlaying(video, true);
    moveTo(video, SAMPLE_DURATION - 15);
    expect(upNext()).not.toBeNull();

    expect(press("Escape")).toBe(false);
    expect(upNext()).toBeNull();
    expect(window.location.hash).toBe(PLAY_HASH);

    moveTo(video, SAMPLE_DURATION - 5);
    advance(15_000);
    expect(upNext()).toBeNull();
    expect(endedSamples(onSample)).toEqual([]);
    expect(window.location.hash).toBe(PLAY_HASH);
    expect(
      screen.getByRole("link", { name: "Next episode" }).getAttribute("href"),
    ).toBe(NEXT.href);
  });

  it("closes the open panel on Escape before it dismisses the card", () => {
    // Asserts: the region with the panel open; the group named Audio & subtitles and the region after each of two Escapes; location.hash.
    window.location.hash = PLAY_HASH;
    const { video } = renderWithNext({
      subtitles: cKeySubtitles(1, vi.fn()),
    });
    moveTo(video, SAMPLE_DURATION - 10);
    openPanel();
    expect(upNext()).toBeNull();

    press("Escape");
    expect(screen.queryByRole("group", { name: PANEL })).toBeNull();
    expect(upNext()).not.toBeNull();
    expect(window.location.hash).toBe(PLAY_HASH);

    press("Escape");
    expect(upNext()).toBeNull();
    expect(window.location.hash).toBe(PLAY_HASH);
  });

  it("peels one layer per Escape: the panel, the card, full screen, then the player", () => {
    // Asserts: after each of four Escapes, the group named Audio & subtitles, the region, exitFullscreen's call count and location.hash.
    window.location.hash = PLAY_HASH;
    const { exit, setFullscreenElement } = stubElementFullscreen();
    const { video } = renderWithNext({
      subtitles: cKeySubtitles(1, vi.fn()),
    });
    moveTo(video, SAMPLE_DURATION - 10);
    setFullscreenElement(document.documentElement);
    openPanel();

    press("Escape");
    expect(screen.queryByRole("group", { name: PANEL })).toBeNull();
    expect(upNext()).not.toBeNull();
    expect(exit).not.toHaveBeenCalled();
    expect(window.location.hash).toBe(PLAY_HASH);

    press("Escape");
    expect(upNext()).toBeNull();
    expect(exit).not.toHaveBeenCalled();
    expect(window.location.hash).toBe(PLAY_HASH);

    press("Escape");
    expect(exit).toHaveBeenCalledTimes(1);
    expect(window.location.hash).toBe(PLAY_HASH);
    setFullscreenElement(null);

    press("Escape");
    expect(exit).toHaveBeenCalledTimes(1);
    expect(window.location.hash).toBe("#/title/movie/42");
  });

  it("hides the card while the panel is open, whether it was showing first or comes due under it", () => {
    // Asserts: the region and the hidden region's hidden attribute with the panel open; the announcer's text when it comes due under the panel.
    const { video } = renderWithNext({
      subtitles: cKeySubtitles(1, vi.fn()),
    });
    moveTo(video, SAMPLE_DURATION - 15);
    expect(upNext()).not.toBeNull();

    openPanel();
    expect(upNext()).toBeNull();
    expect(anyUpNext()?.hasAttribute("hidden")).toBe(true);
    cleanup();

    const later = renderWithNext({
      subtitles: cKeySubtitles(1, vi.fn()),
    });
    moveTo(later.video, SAMPLE_DURATION - 30);
    openPanel();
    moveTo(later.video, SAMPLE_DURATION - 15);
    expect(upNext()).toBeNull();
    expect(anyUpNext()?.hasAttribute("hidden")).toBe(true);
    expect(announcer(later.root).textContent).toBe(
      "Next episode in 10 seconds.",
    );
  });

  it("keeps counting under the open panel and hands over on time", () => {
    // Asserts: the hidden card's number after 4 s; the ended samples and location.hash once ten seconds are up.
    window.location.hash = PLAY_HASH;
    const onSample = vi.fn<(sample: PlaybackSample) => void>();
    const { video } = renderWithNext({
      onSample,
      subtitles: cKeySubtitles(1, vi.fn()),
    });
    setPlaying(video, true);
    moveTo(video, SAMPLE_DURATION - 15);
    openPanel();

    advance(4_000);
    expect(countdown(anyUpNext())).toBe(6);
    expect(endedSamples(onSample)).toEqual([]);

    advance(6_000);
    expect(endedSamples(onSample)).toEqual([
      sampleAt("ended", SAMPLE_DURATION - 15),
    ]);
    expect(window.location.hash).toBe(NEXT.href);
  });

  it("brings the card back where its countdown is when the panel closes", () => {
    // Asserts: the region, its hidden attribute and its number after the panel button closes the panel.
    const { video } = renderWithNext({
      subtitles: cKeySubtitles(1, vi.fn()),
    });
    setPlaying(video, true);
    moveTo(video, SAMPLE_DURATION - 15);
    openPanel();
    advance(3_000);

    fireEvent.click(screen.getByRole("button", { name: PANEL }));

    const card = upNext();
    expect(card).not.toBeNull();
    expect(card?.hasAttribute("hidden")).toBe(false);
    expect(countdown()).toBe(7);
  });

  it("hands over from the overlay's Next episode inside the Up next window", () => {
    // Asserts: the link's href; the fireEvent return value; the ended samples; location.hash after the click.
    window.location.hash = PLAY_HASH;
    const onSample = vi.fn<(sample: PlaybackSample) => void>();
    const { video } = renderWithNext({ onSample });
    moveTo(video, SAMPLE_DURATION - 10);
    const link = screen.getByRole("link", { name: "Next episode" });
    expect(link.getAttribute("href")).toBe(NEXT.href);

    expect(fireEvent.click(link)).toBe(false);

    expect(endedSamples(onSample)).toEqual([
      sampleAt("ended", SAMPLE_DURATION - 10),
    ]);
    expect(window.location.hash).toBe(NEXT.href);
  });

  it("replaces the entry with the next episode from the overlay's Next episode outside the Up next window, recording nothing", () => {
    // Asserts: the link's href; the fireEvent return value; the ended samples; location.hash and history.length after the click.
    window.location.hash = PLAY_HASH;
    const onSample = vi.fn<(sample: PlaybackSample) => void>();
    const { video } = renderWithNext({ onSample });
    moveTo(video, 600);
    const link = screen.getByRole("link", { name: "Next episode" });
    expect(link.getAttribute("href")).toBe(NEXT.href);
    const entries = window.history.length;

    // Prevented: the player navigates, replacing its entry, where the link
    // would push one that Back then returns through.
    expect(fireEvent.click(link)).toBe(false);

    expect(endedSamples(onSample)).toEqual([]);
    expect(window.location.hash).toBe(NEXT.href);
    expect(window.history.length).toBe(entries);
  });

  it("hands over from the overlay inside the window with the card dismissed or under the panel", () => {
    // Asserts: per case, the fireEvent return value and the ended samples after the click.
    window.location.hash = PLAY_HASH;
    const dismissed = vi.fn<(sample: PlaybackSample) => void>();
    const first = renderWithNext({ onSample: dismissed });
    moveTo(first.video, SAMPLE_DURATION - 15);
    fireEvent.click(screen.getByRole("button", { name: "Watch credits" }));
    expect(upNext()).toBeNull();

    expect(
      fireEvent.click(screen.getByRole("link", { name: "Next episode" })),
    ).toBe(false);
    expect(endedSamples(dismissed)).toEqual([
      sampleAt("ended", SAMPLE_DURATION - 15),
    ]);
    cleanup();

    window.location.hash = PLAY_HASH;
    const underPanel = vi.fn<(sample: PlaybackSample) => void>();
    const second = renderWithNext({
      onSample: underPanel,
      subtitles: cKeySubtitles(1, vi.fn()),
    });
    moveTo(second.video, SAMPLE_DURATION - 15);
    openPanel();
    expect(upNext()).toBeNull();

    expect(
      fireEvent.click(screen.getByRole("link", { name: "Next episode" })),
    ).toBe(false);
    expect(endedSamples(underPanel)).toEqual([
      sampleAt("ended", SAMPLE_DURATION - 15),
    ]);
  });

  it.each([
    { label: "Play now", name: "Play now" },
    {
      label: "the overlay's Next episode inside the window",
      name: "Next episode",
    },
  ])(
    "replaces the player's entry with the next episode on a hand-over from $label",
    ({ name }) => {
      // Asserts: location.hash and history.length after the click.
      window.location.hash = PLAY_HASH;
      const { video } = renderWithNext();
      moveTo(video, SAMPLE_DURATION - 10);
      const entries = window.history.length;

      fireEvent.click(screen.getByRole("link", { name }));

      expect(window.location.hash).toBe(NEXT.href);
      expect(window.history.length).toBe(entries);
    },
  );
});

describe("Player edge paths", () => {
  it("goes home on Escape without a context", () => {
    // Asserts: location.hash after Escape; the fireEvent return value.
    window.location.hash = PLAY_HASH;
    render(<Player title="Film" streamUrl={STREAM_URL} />);

    expect(press("Escape")).toBe(false);

    expect(window.location.hash).toBe("#/");
  });

  it("repeats a held arrow's seek but not a held Space's toggle", () => {
    // Asserts: play call count and fireEvent return value for a repeated Space; currentTime and return value for a repeated ArrowRight.
    const { play } = stubPlayback();
    const { video } = renderPlayer();
    stubMedia(video, { currentTime: 100 });
    fireEvent.timeUpdate(video);

    expect(press(" ", { repeat: true })).toBe(false);
    expect(play).not.toHaveBeenCalled();

    expect(press("ArrowRight", { repeat: true })).toBe(false);
    expect(video.currentTime).toBe(110);
  });

  it("raises a muted video's volume from silence and unmutes it", () => {
    // Asserts: video.volume and video.muted after ArrowUp; the announcer's text.
    const { video, root } = renderPlayer();
    stubMedia(video, { muted: true });
    fireEvent.volumeChange(video);

    press("ArrowUp");

    expect(video.volume).toBeCloseTo(0.1, 5);
    expect(video.muted).toBe(false);
    expect(announcer(root).textContent).toBe("Volume 10%");
  });

  it("draws the buffered bar to the end of the range holding the position, else of the last range", () => {
    // Asserts: the width of .player-overlay__buffered at 100 s, 3000 s and 2000 s.
    const starts = [0, 2700, 4320];
    const ends = [1350, 4050, 5400];
    const { video, root } = renderPlayer();
    stubMedia(video, {
      buffered: {
        length: 3,
        start: (index) => starts[index] ?? Number.NaN,
        end: (index) => ends[index] ?? Number.NaN,
      },
    });
    /**
     * The buffered bar's width once the video is at `seconds`.
     *
     * @param seconds - The position.
     * @returns The inline width.
     */
    const widthAt = (seconds: number): string | undefined => {
      moveTo(video, seconds);
      return root.querySelector<HTMLElement>(".player-overlay__buffered")?.style
        .width;
    };

    expect(widthAt(100)).toBe("25%");
    expect(widthAt(3000)).toBe("75%");
    expect(widthAt(2000)).toBe("100%");
  });

  it("toggles play on Space from a focused element that is not a button", () => {
    // Asserts: play call count and the fireEvent return value for Space on a focusable div.
    const { play } = stubPlayback();
    renderPlayer();
    const focusable = document.createElement("div");
    focusable.tabIndex = 0;
    document.body.append(focusable);
    try {
      expect(fireEvent.keyDown(focusable, { key: " " })).toBe(false);
    } finally {
      focusable.remove();
    }
    expect(play).toHaveBeenCalledTimes(1);
  });
});

describe("Player leaving without a history loop", () => {
  it("hands the Back route to onLeave on Escape with nothing open, navigating nothing itself", () => {
    // Asserts: onLeave's calls and argument; the fireEvent return value; location.hash (unchanged).
    window.location.hash = PLAY_HASH;
    const onLeave = vi.fn<(href: string) => void>();
    renderPlayer({ onLeave });

    expect(press("Escape")).toBe(false);

    expect(onLeave).toHaveBeenCalledTimes(1);
    expect(onLeave).toHaveBeenCalledWith("#/title/movie/42");
    expect(window.location.hash).toBe(PLAY_HASH);
  });

  it("hands the Back route to onLeave on a Back click instead of following the link", async () => {
    // Asserts: the Back link's href; the fireEvent return value; onLeave's calls and argument; location.hash (unchanged).
    window.location.hash = PLAY_HASH;
    const onLeave = vi.fn<(href: string) => void>();
    renderPlayer({ onLeave });
    const link = screen.getByRole("link", { name: "Back" });
    expect(link.getAttribute("href")).toBe("#/title/movie/42");

    const followed = fireEvent.click(link);
    // jsdom follows an unprevented link in a queued task: let it run here.
    await flush();

    expect(followed).toBe(false);
    expect(onLeave).toHaveBeenCalledTimes(1);
    expect(onLeave).toHaveBeenCalledWith("#/title/movie/42");
    expect(window.location.hash).toBe(PLAY_HASH);
  });

  it("replaces the player's entry with the Back route on a Back click and on Escape without onLeave", async () => {
    // Asserts: location.hash and history.length after the Back click, then after Escape.
    window.location.hash = PLAY_HASH;
    renderPlayer();
    const clickEntries = window.history.length;

    fireEvent.click(screen.getByRole("link", { name: "Back" }));
    // jsdom follows an unprevented link in a queued task: let it run here.
    await flush();

    expect(window.location.hash).toBe("#/title/movie/42");
    expect(window.history.length).toBe(clickEntries);

    window.location.hash = PLAY_HASH;
    const escapeEntries = window.history.length;

    press("Escape");

    expect(window.location.hash).toBe("#/title/movie/42");
    expect(window.history.length).toBe(escapeEntries);
  });
});

describe("Player click and tap on the video", () => {
  beforeEach(() => {
    vi.useFakeTimers({
      toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
    });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  /**
   * Moves the fake clock on inside `act`.
   *
   * @param ms - How far.
   */
  function advance(ms: number): void {
    act(() => {
      vi.advanceTimersByTime(ms);
    });
  }

  /**
   * Presses and releases a pointer on `target`, as a browser reports a click
   * or a tap: a `pointerdown` of that type, then the `click`.
   *
   * @param target - What is clicked.
   * @param pointerType - `mouse`, `touch` or `pen`.
   */
  function tap(target: Element, pointerType: string): void {
    fireEvent.pointerDown(target, { pointerType });
    fireEvent.click(target);
  }

  it("toggles play on a mouse click", () => {
    // Asserts: play and pause call counts and the announcer's text after a click while paused and one while playing.
    const { play, pause } = stubPlayback();
    const { video, root } = renderPlayer();

    tap(video, "mouse");
    expect(play).toHaveBeenCalledTimes(1);
    expect(announcer(root).textContent).toBe("Playing");
    setPlaying(video, true);

    tap(video, "mouse");
    expect(pause).toHaveBeenCalledTimes(1);
    expect(announcer(root).textContent).toBe("Paused");
  });

  it("counts a click without a pointerdown as a mouse click, a touch pointerdown serving its own click only", () => {
    // Asserts: play call count after a bare click, and after a touch tap followed by a bare click.
    const { play } = stubPlayback();
    const { video } = renderPlayer();

    fireEvent.click(video);
    expect(play).toHaveBeenCalledTimes(1);

    tap(video, "touch");
    expect(play).toHaveBeenCalledTimes(1);
    fireEvent.click(video);
    expect(play).toHaveBeenCalledTimes(2);
  });

  it("shows hidden controls on a touch tap without toggling play", () => {
    // Asserts: player-overlay--hidden right after the tap and at 2999 and 3000 ms after it; play and pause call counts.
    const { play, pause } = stubPlayback();
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    advance(3000);
    expect(overlayHidden(root)).toBe(true);

    tap(video, "touch");
    expect(overlayHidden(root)).toBe(false);
    advance(2999);
    expect(overlayHidden(root)).toBe(false);
    advance(1);
    expect(overlayHidden(root)).toBe(true);

    expect(play).not.toHaveBeenCalled();
    expect(pause).not.toHaveBeenCalled();
  });

  it("hides shown controls on a touch or pen tap without toggling play", () => {
    // Asserts: player-overlay--hidden after each tap; play and pause call counts.
    const { play, pause } = stubPlayback();
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    expect(overlayHidden(root)).toBe(false);

    tap(video, "touch");
    expect(overlayHidden(root)).toBe(true);

    tap(video, "pen");
    expect(overlayHidden(root)).toBe(false);
    tap(video, "pen");
    expect(overlayHidden(root)).toBe(true);

    expect(play).not.toHaveBeenCalled();
    expect(pause).not.toHaveBeenCalled();
  });

  it("neither plays nor hides the controls on a touch tap while paused", () => {
    // Asserts: player-overlay--hidden after the tap and later; play call count.
    const { play } = stubPlayback();
    const { video, root } = renderPlayer();

    tap(video, "touch");
    expect(overlayHidden(root)).toBe(false);
    advance(10_000);
    expect(overlayHidden(root)).toBe(false);
    expect(play).not.toHaveBeenCalled();
  });

  /**
   * Returns the overlay part matching `selector` inside `root`, failing the
   * test if there is none.
   *
   * @param root - The player's root.
   * @param selector - The part's CSS selector, such as `.player-overlay__top`.
   * @returns The part.
   */
  function overlayPart(root: HTMLElement, selector: string): HTMLElement {
    const part = root.querySelector<HTMLElement>(selector);
    if (part === null) {
      throw new Error(`expected ${selector} inside div.player`);
    }
    return part;
  }

  it("leaves mouse clicks on the overlay to the control they hit and hides on a touch tap on the bottom bar", () => {
    // Asserts: play call count after mouse clicks on Play and on the title; player-overlay--hidden after a touch tap on the bottom bar itself while playing.
    const { play } = stubPlayback();
    const { video, root } = renderPlayer();

    tap(button("Play"), "mouse");
    expect(play).toHaveBeenCalledTimes(1);
    tap(screen.getByRole("heading", { level: 2 }), "mouse");
    expect(play).toHaveBeenCalledTimes(1);

    setPlaying(video, true);
    expect(overlayHidden(root)).toBe(false);
    tap(overlayPart(root, ".player-overlay__bottom"), "touch");
    expect(overlayHidden(root)).toBe(true);
  });

  it("hides shown controls on a touch tap on the top bar and a pen tap on the timeline", () => {
    // Asserts: player-overlay--hidden after each tap; play and pause call counts.
    const { play, pause } = stubPlayback();
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    expect(overlayHidden(root)).toBe(false);

    tap(overlayPart(root, ".player-overlay__top"), "touch");
    expect(overlayHidden(root)).toBe(true);

    // A tap on the video brings the controls back so the pen tap starts from shown.
    tap(video, "touch");
    expect(overlayHidden(root)).toBe(false);
    tap(overlayPart(root, ".player-overlay__timeline"), "pen");
    expect(overlayHidden(root)).toBe(true);

    expect(play).not.toHaveBeenCalled();
    expect(pause).not.toHaveBeenCalled();
  });

  it("keeps the controls shown on a touch tap on the Back link, the title or a control button", () => {
    // Asserts: player-overlay--hidden after each tap; video.muted after the Mute tap.
    stubPlayback();
    const { video, root } = renderPlayer();
    setPlaying(video, true);

    tap(screen.getByRole("link", { name: "Back" }), "touch");
    expect(overlayHidden(root)).toBe(false);

    tap(screen.getByRole("heading", { level: 2 }), "touch");
    expect(overlayHidden(root)).toBe(false);

    tap(button("Mute"), "touch");
    expect(video.muted).toBe(true);
    expect(overlayHidden(root)).toBe(false);
  });

  it("does nothing on a mouse click on a bar's empty part", () => {
    // Asserts: player-overlay--hidden after the click; play and pause call counts.
    const { play, pause } = stubPlayback();
    const { video, root } = renderPlayer();
    setPlaying(video, true);

    tap(overlayPart(root, ".player-overlay__bottom"), "mouse");
    expect(overlayHidden(root)).toBe(false);
    expect(play).not.toHaveBeenCalled();
    expect(pause).not.toHaveBeenCalled();
  });

  it("keeps the controls shown on a bare click after a cancelled touch press on the bottom bar", () => {
    // Asserts: player-overlay--hidden after the bare click that follows a touch pointerdown and pointercancel; play and pause call counts.
    const { play, pause } = stubPlayback();
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    const bottom = overlayPart(root, ".player-overlay__bottom");

    fireEvent.pointerDown(bottom, { pointerType: "touch" });
    fireEvent.pointerCancel(bottom, { pointerType: "touch" });
    fireEvent.click(bottom);

    expect(overlayHidden(root)).toBe(false);
    expect(play).not.toHaveBeenCalled();
    expect(pause).not.toHaveBeenCalled();
  });

  it("plays on a bare click after a cancelled touch press while paused", () => {
    // Asserts: play call count and player-overlay--hidden before and after the bare click that follows a touch pointerdown and pointercancel.
    const { play } = stubPlayback();
    const { video, root } = renderPlayer();

    fireEvent.pointerDown(video, { pointerType: "touch" });
    fireEvent.pointerCancel(video, { pointerType: "touch" });
    const hiddenBefore = overlayHidden(root);

    fireEvent.click(video);
    expect(play).toHaveBeenCalledTimes(1);
    expect(overlayHidden(root)).toBe(hiddenBefore);
  });

  it("pauses rather than hiding the controls on a bare click after a cancelled touch press while playing", () => {
    // Asserts: pause and play call counts and player-overlay--hidden after the bare click that follows a touch pointerdown and pointercancel.
    const { play, pause } = stubPlayback();
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    expect(overlayHidden(root)).toBe(false);

    fireEvent.pointerDown(video, { pointerType: "touch" });
    fireEvent.pointerCancel(video, { pointerType: "touch" });

    fireEvent.click(video);
    expect(pause).toHaveBeenCalledTimes(1);
    expect(play).not.toHaveBeenCalled();
    expect(overlayHidden(root)).toBe(false);
  });

  it("forgets a touch press on a bar's empty part once a control in the bar is pressed, so a later bare click on the bar keeps the controls shown", () => {
    // Asserts: video.muted after the Mute tap; player-overlay--hidden after the bare click on the bottom bar.
    stubPlayback();
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    const bottom = overlayPart(root, ".player-overlay__bottom");

    // A touch press on the bar's empty part that no click and no cancel follows.
    fireEvent.pointerDown(bottom, { pointerType: "touch" });
    tap(button("Mute"), "touch");
    expect(video.muted).toBe(true);
    fireEvent.click(bottom);

    expect(overlayHidden(root)).toBe(false);
  });

  /**
   * Renders the player with subtitles, so it has an Audio & subtitles panel,
   * plays it and opens the panel.
   *
   * @returns The `render` result, the video and the player's root.
   */
  function renderWithOpenPanel() {
    const rendered = renderPlayer({
      subtitles: {
        tracks: SUBTITLE_TRACKS,
        selected: 0,
        onSelect: vi.fn(),
        src: null,
        failed: false,
      },
    });
    setPlaying(rendered.video, true);
    openPanel();
    return rendered;
  }

  /**
   * Returns the Subtitles menu inside the open panel.
   *
   * @returns The menu's `select`.
   */
  function subtitlesMenu(): HTMLElement {
    return within(screen.getByRole("group", { name: PANEL })).getByRole(
      "combobox",
      { name: "Subtitles" },
    );
  }

  it("keeps the controls shown on a touch tap on a menu inside the open Audio & subtitles panel and on the panel itself", () => {
    // Asserts: player-overlay--hidden after each tap.
    stubPlayback();
    const { root } = renderWithOpenPanel();
    expect(overlayHidden(root)).toBe(false);

    tap(subtitlesMenu(), "touch");
    expect(overlayHidden(root)).toBe(false);

    tap(screen.getByRole("group", { name: PANEL }), "touch");
    expect(overlayHidden(root)).toBe(false);
  });

  it.each<{ label: string; find: () => HTMLElement }>([
    { label: "the Subtitles menu inside it", find: () => subtitlesMenu() },
    {
      label: "the panel itself",
      find: () => screen.getByRole("group", { name: PANEL }),
    },
  ])(
    "notes no bar press for a touch press on $label, so once Escape closes the panel a bare click on the bottom bar keeps the controls shown",
    ({ find }) => {
      // Asserts: player-overlay--hidden after Escape closes the panel and after the bare click on the bottom bar.
      stubPlayback();
      const { root } = renderWithOpenPanel();

      // A touch press on the open panel that no click and no cancel follows.
      fireEvent.pointerDown(find(), { pointerType: "touch" });
      press("Escape");
      expect(screen.queryByRole("group", { name: PANEL })).toBeNull();
      expect(overlayHidden(root)).toBe(false);

      fireEvent.click(overlayPart(root, ".player-overlay__bottom"));
      expect(overlayHidden(root)).toBe(false);
    },
  );

  it("keeps the controls shown on a bare click on Mute after a touch press on the bottom bar's empty part, and on a later bare click on that bar", () => {
    // Asserts: video.muted and player-overlay--hidden after the bare Mute click; player-overlay--hidden after the bare click on the bottom bar.
    stubPlayback();
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    const bottom = overlayPart(root, ".player-overlay__bottom");

    // A touch press on the bar's empty part that no click and no cancel follows.
    fireEvent.pointerDown(bottom, { pointerType: "touch" });
    fireEvent.click(button("Mute"));
    expect(video.muted).toBe(true);
    expect(overlayHidden(root)).toBe(false);

    fireEvent.click(bottom);
    expect(overlayHidden(root)).toBe(false);
  });
});

describe("Player autoplay on open", () => {
  it("seeks to startAt and then plays as a title opens without resume", () => {
    // Asserts: video.currentTime; play call count and the currentTime it saw.
    const seenAtPlay: number[] = [];
    const play = vi
      .spyOn(HTMLMediaElement.prototype, "play")
      .mockImplementation(function (this: HTMLMediaElement) {
        seenAtPlay.push(this.currentTime);
        return Promise.resolve();
      });
    const { container } = render(
      <Player title="Film" streamUrl={STREAM_URL} startAt={25} />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 0);

    fireEvent.loadedMetadata(video);

    expect(video.currentTime).toBe(25);
    expect(play).toHaveBeenCalledTimes(1);
    expect(seenAtPlay).toEqual([25]);
  });

  it("swallows a refused autoplay quietly and leaves Play to the viewer", async () => {
    // Asserts: no console calls of any method; play call count after the load and after pressing Play; the Play button while paused.
    const spies = CONSOLE_METHODS.map((method) =>
      vi.spyOn(console, method).mockImplementation(() => undefined),
    );
    const play = vi
      .spyOn(HTMLMediaElement.prototype, "play")
      .mockImplementation(() =>
        Promise.reject(new DOMException("autoplay refused", "NotAllowedError")),
      );
    const { video } = renderPlayer();

    fireEvent.loadedMetadata(video);
    // Lets the rejection's handlers run; a leaked one fails the run.
    await flush();

    expect(play).toHaveBeenCalledTimes(1);
    expect(spies.flatMap((spy) => spy.mock.calls)).toEqual([]);
    // Still paused, so the control still offers Play, not Pause.
    expect(screen.queryByRole("button", { name: "Pause" })).toBeNull();

    fireEvent.click(button("Play"));
    await flush();

    expect(play).toHaveBeenCalledTimes(2);
  });

  it("plays a renewed URL's load again only when asked to resume", () => {
    // Asserts: play call count after the first load, a renewal without resume, and one with resume.
    const { play } = stubPlayback();
    const { container, rerender } = render(
      <Player title="Film" streamUrl={STREAM_URL} />,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 0);

    fireEvent.loadedMetadata(video);
    expect(play).toHaveBeenCalledTimes(1);

    // Renewed after an error while paused: the page asks for no resume.
    rerender(
      <Player
        title="Film"
        streamUrl="/stream/renewed.sig"
        startAt={12}
        resume={false}
      />,
    );
    fireEvent.loadedMetadata(video);
    expect(play).toHaveBeenCalledTimes(1);

    // Renewed after an error while playing: the page asks to resume.
    rerender(
      <Player
        title="Film"
        streamUrl="/stream/renewed-again.sig"
        startAt={12}
        resume
      />,
    );
    fireEvent.loadedMetadata(video);
    expect(play).toHaveBeenCalledTimes(2);
  });

  it.each([
    { browserKind: "element full screen", element: true },
    { browserKind: "only Safari's player", element: false },
  ])(
    "asks for no full screen as it autoplays, but the first pressed Play still does, with $browserKind",
    ({ element }) => {
      // Asserts: play's, requestFullscreen's and webkitEnterFullscreen's call counts after the load and after pressing Play.
      const { request } = stubElementFullscreen({ request: element });
      const enter = element ? vi.fn() : stubVideoFullscreen();
      const { play } = stubPlayback();
      const { video } = renderPlayer({ fullscreenOnPlay: true });

      fireEvent.loadedMetadata(video);

      expect(play).toHaveBeenCalledTimes(1);
      expect(request).not.toHaveBeenCalled();
      expect(enter).not.toHaveBeenCalled();

      // A refused or not yet started autoplay leaves the video paused.
      fireEvent.click(button("Play"));

      expect(play).toHaveBeenCalledTimes(2);
      expect(request).toHaveBeenCalledTimes(element ? 1 : 0);
      expect(enter).toHaveBeenCalledTimes(element ? 0 : 1);
    },
  );
});

describe("Player stalls (#56)", () => {
  beforeEach(() => {
    vi.useFakeTimers({
      toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
    });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  /**
   * Moves the fake clock on inside `act`.
   *
   * @param ms - How far.
   */
  function advance(ms: number): void {
    act(() => {
      vi.advanceTimersByTime(ms);
    });
  }

  it("hands a video left waiting while playing to onError as a stall at its position", () => {
    // Asserts: onError's call count just before STALL_RENEW_MS, then its calls and arguments at it.
    const onError = vi.fn();
    const { video } = renderPlayer({ onError });
    setPlaying(video, true);
    stubMedia(video, { currentTime: 1234.5 });

    fireEvent(video, new Event("waiting"));
    advance(STALL_RENEW_MS - 1);
    expect(onError).not.toHaveBeenCalled();
    advance(1);

    expect(onError.mock.calls).toEqual([
      [1234.5, { playing: true, stalled: true }],
    ]);
  });

  it("hands the stall to the latest onError after a rerender", () => {
    // Asserts: each onError mock's calls once the stall is reported.
    const first = vi.fn();
    const second = vi.fn();
    const { video, rerender } = renderPlayer({ onError: first });
    setPlaying(video, true);
    stubMedia(video, { currentTime: 60 });

    fireEvent(video, new Event("waiting"));
    advance(4000);
    rerender(
      <Player
        title="The Third Man"
        streamUrl={STREAM_URL}
        context={MOVIE_CONTEXT}
        onError={second}
      />,
    );
    advance(STALL_RENEW_MS - 4000);

    expect(first).not.toHaveBeenCalled();
    expect(second.mock.calls).toEqual([[60, { playing: true, stalled: true }]]);
  });
});

describe("Player buffering (#61)", () => {
  beforeEach(() => {
    vi.useFakeTimers({
      toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"],
    });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  /**
   * Moves the fake clock on inside `act`.
   *
   * @param ms - How far.
   */
  function advance(ms: number): void {
    act(() => {
      vi.advanceTimersByTime(ms);
    });
  }

  /**
   * The number of buffering spinners in the player.
   *
   * @param root - The player's root.
   * @returns How many `.player-overlay__buffering` elements it holds.
   */
  function spinners(root: HTMLElement): number {
    return root.querySelectorAll(".player-overlay__buffering").length;
  }

  /**
   * Fires `waiting` on the video, as a browser does when it runs out of data.
   *
   * @param video - The element under test.
   */
  function wait(video: HTMLVideoElement): void {
    fireEvent(video, new Event("waiting"));
  }

  /**
   * The events that end a wait, each with the element state a browser
   * leaves behind it.
   */
  const WAIT_ENDINGS: { type: string; state: MediaValues }[] = [
    { type: "playing", state: { paused: false } },
    { type: "pause", state: { paused: true } },
    { type: "ended", state: { paused: true, ended: true } },
    { type: "emptied", state: { paused: true } },
  ];

  /**
   * Gives the video the state an ending event leaves, then fires it.
   *
   * @param video - The element under test.
   * @param ending - One of {@link WAIT_ENDINGS}.
   */
  function endWait(
    video: HTMLVideoElement,
    ending: { type: string; state: MediaValues },
  ): void {
    stubMedia(video, ending.state);
    fireEvent(video, new Event(ending.type));
  }

  it("shows the spinner for a waiting while playing, and not for one while paused", () => {
    // Asserts: the number of spinners after waiting while paused (0), then after play and waiting (1).
    const { video, root } = renderPlayer();

    wait(video);
    expect(spinners(root)).toBe(0);

    setPlaying(video, true);
    wait(video);

    expect(spinners(root)).toBe(1);
  });

  it.each(WAIT_ENDINGS)("hides the spinner on $type", (ending) => {
    // Asserts: the number of spinners after waiting (1) and after the ending event (0).
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    wait(video);
    expect(spinners(root)).toBe(1);

    endWait(video, ending);

    expect(spinners(root)).toBe(0);
  });

  it("keeps the spinner through a timeupdate at the same position and a progress, and hides it once the position moved", () => {
    // Asserts: the number of spinners after a timeupdate at the same position (1), after a progress (1) and after a timeupdate that moved (0).
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    wait(video);

    fireEvent.timeUpdate(video);
    expect(spinners(root)).toBe(1);
    fireEvent.progress(video);
    expect(spinners(root)).toBe(1);

    stubMedia(video, { currentTime: 0.25 });
    fireEvent.timeUpdate(video);

    expect(spinners(root)).toBe(0);
  });

  it("shows the spinner while reconnecting with no waiting, and none without", () => {
    // Asserts: the number of spinners with reconnecting (1) and without it (0).
    const reconnecting = renderPlayer({ reconnecting: true });
    expect(spinners(reconnecting.root)).toBe(1);
    cleanup();

    const { root } = renderPlayer();

    expect(spinners(root)).toBe(0);
  });

  it("announces Buffering… only once a wait has lasted BUFFERING_ANNOUNCE_MS", () => {
    // Asserts: BUFFERING_ANNOUNCE_MS (2000); the announcer's text a millisecond before it ("") and at it ("Buffering…").
    expect(BUFFERING_ANNOUNCE_MS).toBe(2000);
    const { video, root } = renderPlayer();
    setPlaying(video, true);

    wait(video);
    advance(BUFFERING_ANNOUNCE_MS - 1);
    expect(announcer(root).textContent).toBe("");
    advance(1);

    expect(announcer(root).textContent).toBe("Buffering…");
  });

  it("never announces a wait that ends before BUFFERING_ANNOUNCE_MS", () => {
    // Asserts: the number of spinners mid-wait (1); the announcer's text a millisecond before the delay and long after playing ended the wait ("").
    const { video, root } = renderPlayer();
    setPlaying(video, true);

    wait(video);
    advance(BUFFERING_ANNOUNCE_MS - 1);
    expect(spinners(root)).toBe(1);
    expect(announcer(root).textContent).toBe("");
    endWait(video, { type: "playing", state: { paused: false } });
    advance(BUFFERING_ANNOUNCE_MS * 2);

    expect(announcer(root).textContent).toBe("");
  });

  it.each(WAIT_ENDINGS)(
    "clears an announced Buffering… when $type ends the wait",
    (ending) => {
      // Asserts: the announcer's text after the delay ("Buffering…") and after the ending event ("").
      const { video, root } = renderPlayer();
      setPlaying(video, true);
      wait(video);
      advance(BUFFERING_ANNOUNCE_MS);
      expect(announcer(root).textContent).toBe("Buffering…");

      endWait(video, ending);

      expect(announcer(root).textContent).toBe("");
    },
  );

  it("announces a second long wait again", () => {
    // Asserts: the announcer's text after the first wait ends (""), a millisecond before the second's delay ("") and at it ("Buffering…").
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    wait(video);
    advance(BUFFERING_ANNOUNCE_MS);
    expect(announcer(root).textContent).toBe("Buffering…");
    endWait(video, { type: "playing", state: { paused: false } });
    expect(announcer(root).textContent).toBe("");

    wait(video);
    advance(BUFFERING_ANNOUNCE_MS - 1);
    expect(announcer(root).textContent).toBe("");
    advance(1);

    expect(announcer(root).textContent).toBe("Buffering…");
  });

  it("never announces Buffering… for reconnecting alone", () => {
    // Asserts: the number of spinners (1); the announcer's text three delays later ("").
    const { root } = renderPlayer({ reconnecting: true });
    expect(spinners(root)).toBe(1);

    advance(BUFFERING_ANNOUNCE_MS * 3);

    expect(announcer(root).textContent).toBe("");
  });

  it("ends an announced wait on a media error, which still reaches onError", () => {
    // Asserts: the announcer's text before the error ("Buffering…") and after it (""); the number of spinners after it (0); onError's calls and arguments.
    const onError = vi.fn();
    const { video, root } = renderPlayer({ onError });
    setPlaying(video, true);
    stubMedia(video, { currentTime: 321 });
    wait(video);
    advance(BUFFERING_ANNOUNCE_MS);
    expect(announcer(root).textContent).toBe("Buffering…");

    fireEvent.error(video);

    expect(spinners(root)).toBe(0);
    expect(announcer(root).textContent).toBe("");
    expect(onError.mock.calls).toEqual([
      [321, { code: undefined, playing: true }],
    ]);
  });

  it("ends a wait on a media error before it is announced, and never announces it", () => {
    // Asserts: the number of spinners after the error (0); the announcer's text a delay later ("").
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    wait(video);
    advance(BUFFERING_ANNOUNCE_MS - 1);

    fireEvent.error(video);
    expect(spinners(root)).toBe(0);
    advance(BUFFERING_ANNOUNCE_MS);

    expect(announcer(root).textContent).toBe("");
  });

  it("does not restart the delay on a second waiting during a wait", () => {
    // Asserts: the announcer's text a millisecond before the first waiting's delay ("") and at it ("Buffering…").
    const { video, root } = renderPlayer();
    setPlaying(video, true);

    wait(video);
    advance(BUFFERING_ANNOUNCE_MS - 1);
    wait(video);
    expect(announcer(root).textContent).toBe("");
    advance(1);

    expect(announcer(root).textContent).toBe("Buffering…");
  });

  it("leaves no timer behind and announces nothing when unmounted mid-wait", () => {
    // Asserts: vi.getTimerCount() after unmount (0); the detached announcer's text a delay later (""); console.error's calls (none).
    const error = vi.spyOn(console, "error");
    const { video, root, unmount } = renderPlayer();
    const status = announcer(root);
    setPlaying(video, true);
    wait(video);
    advance(BUFFERING_ANNOUNCE_MS - 1);

    unmount();

    expect(vi.getTimerCount()).toBe(0);
    advance(BUFFERING_ANNOUNCE_MS);
    expect(status.textContent).toBe("");
    expect(error).not.toHaveBeenCalled();
  });

  it("keeps another announcement made during a wait when the wait ends", () => {
    // Asserts: the announcer's text after the delay ("Buffering…"), after Mute ("Muted") and after playing ("Muted").
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    wait(video);
    advance(BUFFERING_ANNOUNCE_MS);
    expect(announcer(root).textContent).toBe("Buffering…");

    fireEvent.click(button("Mute"));
    fireEvent.volumeChange(video);
    expect(announcer(root).textContent).toBe("Muted");
    endWait(video, { type: "playing", state: { paused: false } });

    expect(announcer(root).textContent).toBe("Muted");
  });

  it("draws one spinner for a wait while reconnecting, kept after playing until reconnecting ends", () => {
    // Asserts: the number of spinners after waiting (1), after playing (1) and after a rerender without reconnecting (0).
    const { video, root, rerender } = renderPlayer({ reconnecting: true });
    setPlaying(video, true);

    wait(video);
    expect(spinners(root)).toBe(1);
    endWait(video, { type: "playing", state: { paused: false } });
    expect(spinners(root)).toBe(1);
    rerender(
      <Player
        title="The Third Man"
        streamUrl={STREAM_URL}
        context={MOVIE_CONTEXT}
        reconnecting={false}
      />,
    );

    expect(spinners(root)).toBe(0);
  });

  it("keeps the spinner through a play during the wait, and still announces it", () => {
    // Asserts: the number of spinners after play (1); the announcer's text at the delay ("Buffering…").
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    wait(video);

    setPlaying(video, true);
    expect(spinners(root)).toBe(1);
    advance(BUFFERING_ANNOUNCE_MS);

    expect(announcer(root).textContent).toBe("Buffering…");
  });

  it("clears an announced Buffering… when a timeupdate after the position moved ends the wait", () => {
    // Asserts: the announcer's text after the delay ("Buffering…") and after the timeupdate that moved ("").
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    wait(video);
    advance(BUFFERING_ANNOUNCE_MS);
    expect(announcer(root).textContent).toBe("Buffering…");

    stubMedia(video, { currentTime: 0.25 });
    fireEvent.timeUpdate(video);

    expect(announcer(root).textContent).toBe("");
  });

  it("hides the spinner on a loadstart during the wait", () => {
    // Asserts: the number of spinners after waiting (1) and after loadstart (0).
    const { video, root } = renderPlayer();
    setPlaying(video, true);
    wait(video);
    expect(spinners(root)).toBe(1);

    fireEvent.loadStart(video);

    expect(spinners(root)).toBe(0);
  });

  it("shows no spinner for a stalled while playing", () => {
    // Asserts: the number of spinners after stalled (0).
    const { video, root } = renderPlayer();
    setPlaying(video, true);

    fireEvent(video, new Event("stalled"));

    expect(spinners(root)).toBe(0);
  });

  it("hands no stall to onError after a media error during a wait", () => {
    // Asserts: onError's calls and arguments STALL_RENEW_MS after the error (the error's own only).
    const onError = vi.fn();
    const { video } = renderPlayer({ onError });
    setPlaying(video, true);
    stubMedia(video, { currentTime: 321 });
    wait(video);
    advance(BUFFERING_ANNOUNCE_MS);

    fireEvent.error(video);
    advance(STALL_RENEW_MS);

    expect(onError.mock.calls).toEqual([
      [321, { code: undefined, playing: true }],
    ]);
  });

  it.each([
    { type: "emptied", pausedBefore: false, pausedAfter: true },
    { type: "playing", pausedBefore: true, pausedAfter: false },
    { type: "waiting", pausedBefore: true, pausedAfter: false },
  ])(
    "mirrors the play state on $type alone",
    ({ type, pausedBefore, pausedAfter }) => {
      // Asserts: the button named Play or Pause before the event and after it.
      const { video } = renderPlayer();
      setPlaying(video, !pausedBefore);
      expect(button(pausedBefore ? "Play" : "Pause")).toBeDefined();

      stubMedia(video, { paused: pausedAfter });
      fireEvent(video, new Event(type));

      expect(button(pausedAfter ? "Play" : "Pause")).toBeDefined();
    },
  );
});

/**
 * Renders the player while the document element is already full screen, as
 * the tap on a link that opens it leaves a phone or tablet (#57): element
 * full screen is offered, and the document element is made the full-screen
 * element before the player mounts.
 *
 * @param props - Props over {@link renderPlayer}'s defaults.
 * @returns {@link renderPlayer}'s result, the `requestFullscreen` mock, and
 *   `setFullscreenElement` to end or change full screen afterwards.
 */
function renderInFullscreen(props: Partial<PlayerProps>) {
  const { request, exit, setFullscreenElement } = stubElementFullscreen();
  setFullscreenElement(document.documentElement);
  return { ...renderPlayer(props), request, exit, setFullscreenElement };
}

describe("Player mounted in full screen (#57)", () => {
  it.each([{ fullscreenOnPlay: true }, { fullscreenOnPlay: false }])(
    "offers Exit full screen at once with fullscreenOnPlay $fullscreenOnPlay",
    ({ fullscreenOnPlay }) => {
      // Asserts: the number of buttons named Exit full screen (one) and Full screen (none).
      renderInFullscreen({ fullscreenOnPlay });

      expect(
        screen.queryAllByRole("button", { name: "Exit full screen" }).length,
      ).toBe(1);
      expect(
        screen.queryAllByRole("button", { name: "Full screen" }).length,
      ).toBe(0);
    },
  );

  it("neither asks for full screen again nor leaves it on the first pressed Play", () => {
    // Asserts: requestFullscreen's and exitFullscreen's call counts (none); play's call count (one).
    const { play } = stubPlayback();
    const { request, exit } = renderInFullscreen({ fullscreenOnPlay: true });

    fireEvent.click(button("Play"));

    expect(request).not.toHaveBeenCalled();
    expect(exit).not.toHaveBeenCalled();
    expect(play).toHaveBeenCalledTimes(1);
  });

  it("hands the Back route to onLeave once when that full screen ends", () => {
    // Asserts: onLeave's calls and argument after the fullscreenchange to none.
    const onLeave = vi.fn<(href: string) => void>();
    const { setFullscreenElement } = renderInFullscreen({
      fullscreenOnPlay: true,
      onLeave,
    });
    expect(onLeave).not.toHaveBeenCalled();

    setFullscreenElement(null);

    expect(onLeave).toHaveBeenCalledTimes(1);
    expect(onLeave).toHaveBeenCalledWith("#/title/movie/42");
  });

  it("stays when that full screen ends after the video has ended", () => {
    // Asserts: onLeave's call count (none) after the fullscreenchange to none, with ended true.
    const onLeave = vi.fn<(href: string) => void>();
    const { video, setFullscreenElement } = renderInFullscreen({
      fullscreenOnPlay: true,
      onLeave,
    });
    stubMedia(video, { ended: true });

    setFullscreenElement(null);

    expect(onLeave).not.toHaveBeenCalled();
  });

  it("leaves once when Back is pressed and that full screen ends after it", () => {
    // Asserts: onLeave's call count after Back, then after the fullscreenchange to none.
    const onLeave = vi.fn<(href: string) => void>();
    const { setFullscreenElement } = renderInFullscreen({
      fullscreenOnPlay: true,
      onLeave,
    });

    fireEvent.click(screen.getByRole("link", { name: "Back" }));
    expect(onLeave).toHaveBeenCalledTimes(1);
    // The app ends full screen with the route change, after the fact.
    setFullscreenElement(null);

    expect(onLeave).toHaveBeenCalledTimes(1);
  });

  it("stays on a desktop when that full screen ends", () => {
    // Asserts: onLeave's call count (none) after the fullscreenchange to none; the button named Full screen.
    const onLeave = vi.fn<(href: string) => void>();
    const { setFullscreenElement } = renderInFullscreen({
      fullscreenOnPlay: false,
      onLeave,
    });

    setFullscreenElement(null);

    expect(onLeave).not.toHaveBeenCalled();
    expect(button("Full screen")).toBeDefined();
  });
});

describe("Player on a shared video (#108)", () => {
  /**
   * The `load()` the provider calls as it unmounts (#121), stood in for every
   * test here: jsdom implements none, and `cleanup()` unmounts the provider
   * even where the test does not.
   */
  let loads: MediaLoad;

  beforeEach(() => {
    loads = stubMediaLoad();
    // A player under a provider pauses the element as it leaves (#120); a
    // test that counts those calls takes its own spy, which wins.
    stubMediaPause();
  });

  /** The class the provider's host carries while no player is mounted (#120). */
  const PARKED = "player__video-host--parked";

  /**
   * Returns the provider's own host, failing the test if there is not exactly
   * one.
   *
   * @param container - The element `render` mounted into.
   * @returns The `.player__video-host--shared` element.
   */
  function sharedHost(container: HTMLElement): HTMLElement {
    const hosts = container.querySelectorAll<HTMLElement>(
      ".player__video-host--shared",
    );
    expect(hosts.length, "the provider's shared hosts").toBe(1);
    const host = hosts[0];
    if (host === undefined) {
      throw new Error("expected a .player__video-host--shared");
    }
    return host;
  }

  /**
   * Returns the player's own `.player__video-host`, the press surface,
   * failing the test if there is none.
   *
   * @param root - The player's root.
   * @returns The host inside the player's stage.
   */
  function ownHost(root: HTMLElement): HTMLElement {
    const host = root.querySelector<HTMLElement>(".player__video-host");
    if (host === null) {
      throw new Error("expected a .player__video-host inside div.player");
    }
    return host;
  }

  /**
   * Watches the whole document for removed nodes from now until the test
   * finishes, so a node taken out and put back within one commit is seen.
   *
   * @returns A reader of every node removed so far, the records the observer
   *   has not delivered yet included.
   */
  function watchRemovedNodes(): () => Node[] {
    const removed: Node[] = [];
    /**
     * Notes the removed nodes of each record.
     *
     * @param records - The observer's mutation records.
     */
    const collect = (records: MutationRecord[]): void => {
      for (const record of records) {
        removed.push(...Array.from(record.removedNodes));
      }
    };
    const observer = new MutationObserver(collect);
    observer.observe(document, { childList: true, subtree: true });
    onTestFinished(() => {
      observer.disconnect();
    });
    return () => {
      collect(observer.takeRecords());
      return [...removed];
    };
  }

  it("plays on the provider's element, which stays in the provider's host, parked, paused once and with its src, when the player unmounts, and plays it again under the next player", () => {
    // Asserts: the <video> is useSharedVideo's element; after unmount its isConnected, parentElement, the host's parked class, the elements pause was called on, and src; the next player's <video>, its src, parent and the host's parked class; the elements play was called on after each first loadedmetadata.
    const playedOn: HTMLMediaElement[] = [];
    vi.spyOn(HTMLMediaElement.prototype, "play").mockImplementation(function (
      this: HTMLMediaElement,
    ) {
      playedOn.push(this);
      return Promise.resolve();
    });
    const pause = vi
      .spyOn(HTMLMediaElement.prototype, "pause")
      .mockImplementation(() => undefined);
    const shared: { video: HTMLVideoElement | null } = { video: null };
    /** Hands the provider's element to the test. */
    function CaptureSharedVideo(): null {
      shared.video = useSharedVideo();
      return null;
    }
    const nextUrl = "/stream/next.episode";

    const { container, rerender } = render(
      <SharedVideoProvider>
        <CaptureSharedVideo />
        <Player title="Episode 1" streamUrl={STREAM_URL} />
      </SharedVideoProvider>,
    );
    const video = onlyVideo(container);
    expect(video, "the player's <video> is the provider's").toBe(shared.video);
    stubCurrentTime(video, 0);
    fireEvent.loadedMetadata(video);
    expect(playedOn).toEqual([video]);

    rerender(
      <SharedVideoProvider>
        <CaptureSharedVideo />
      </SharedVideoProvider>,
    );
    expect(video.isConnected, "the element once its player left").toBe(true);
    const host = sharedHost(container);
    expect(video.parentElement, "the element's parent").toBe(host);
    expect(host.classList.contains(PARKED), "the host parked").toBe(true);
    expect(pause.mock.contexts, "the elements pause was called on").toEqual([
      video,
    ]);
    expect(video.getAttribute("src")).toBe(STREAM_URL);

    rerender(
      <SharedVideoProvider>
        <CaptureSharedVideo />
        <Player title="Episode 2" streamUrl={nextUrl} />
      </SharedVideoProvider>,
    );
    expect(onlyVideo(container), "the next player's <video>").toBe(video);
    expect(video.getAttribute("src")).toBe(nextUrl);
    expect(video.parentElement, "the element's parent under the next").toBe(
      host,
    );
    expect(host.classList.contains(PARKED), "the host parked").toBe(false);
    fireEvent.loadedMetadata(video);
    expect(playedOn).toEqual([video, video]);
  });

  it("leaves the element in the provider's host while mounted, unparked, its stage hosted and its own host empty", () => {
    // Asserts: the element's parentElement and whether the root contains it; the host's parked class; the root's player--hosted class; the child count of the root's own .player__video-host.
    stubPlayback();
    const { container } = render(
      <SharedVideoProvider>
        <Player title="Episode 1" streamUrl={STREAM_URL} />
      </SharedVideoProvider>,
    );
    const video = onlyVideo(container);
    const root = playerRoot(container);

    const host = sharedHost(container);
    expect(video.parentElement, "the element's parent").toBe(host);
    expect(root.contains(video), "the element inside the player's stage").toBe(
      false,
    );
    expect(host.classList.contains(PARKED), "the host parked").toBe(false);
    expect(root.classList.contains("player--hosted"), "the stage hosted").toBe(
      true,
    );
    expect(ownHost(root).childElementCount, "the player's own host").toBe(0);
  });

  it("never takes the element out of the page when one player replaces the next in one commit, pausing it once and leaving the host unparked", () => {
    // Asserts: the removed nodes that are or hold the element; its isConnected and parentElement after the swap; the host's parked class; the elements pause was called on.
    const { pause } = stubPlayback();
    const { container, rerender } = render(
      <SharedVideoProvider>
        <Player key="episode-1" title="Episode 1" streamUrl={STREAM_URL} />
      </SharedVideoProvider>,
    );
    const video = onlyVideo(container);
    const removed = watchRemovedNodes();

    rerender(
      <SharedVideoProvider>
        <Player
          key="episode-2"
          title="Episode 2"
          streamUrl="/stream/next.episode"
        />
      </SharedVideoProvider>,
    );

    expect(
      removed().filter((node) => node === video || node.contains(video)),
      "removed nodes that are or hold the element",
    ).toEqual([]);
    expect(video.isConnected, "the element after the swap").toBe(true);
    const host = sharedHost(container);
    expect(video.parentElement, "the element's parent").toBe(host);
    expect(host.classList.contains(PARKED), "the host parked").toBe(false);
    expect(pause.mock.contexts, "the elements pause was called on").toEqual([
      video,
    ]);
  });

  it("plays on a mouse click on the player's own host and hides the shown controls on a touch tap there", () => {
    // Asserts: play's call count after the click and after the tap; player-overlay--hidden after the tap.
    const { play } = stubPlayback();
    const { container } = render(
      <SharedVideoProvider>
        <Player title="Episode 1" streamUrl={STREAM_URL} />
      </SharedVideoProvider>,
    );
    const video = onlyVideo(container);
    const root = playerRoot(container);
    stubMedia(video, { currentTime: 0, duration: 5400, paused: true });
    fireEvent.durationChange(video);
    const surface = ownHost(root);

    fireEvent.pointerDown(surface, { pointerType: "mouse" });
    fireEvent.click(surface);
    expect(play).toHaveBeenCalledTimes(1);

    setPlaying(video, true);
    expect(overlayHidden(root), "the controls before the tap").toBe(false);
    fireEvent.pointerDown(surface, { pointerType: "touch" });
    fireEvent.click(surface);
    expect(overlayHidden(root), "the controls after the tap").toBe(true);
    expect(play).toHaveBeenCalledTimes(1);
  });

  it("puts the subtitle <track> inside the provider's element", () => {
    // Asserts: the <track> elements inside the element and the src of the one.
    stubPlayback();
    const { container } = render(
      <SharedVideoProvider>
        <Player
          title="Episode 1"
          streamUrl={STREAM_URL}
          subtitles={{
            tracks: SUBTITLE_TRACKS,
            selected: 0,
            onSelect: vi.fn(),
            src: SUBTITLE_SRC,
            failed: false,
          }}
        />
      </SharedVideoProvider>,
    );

    const tracks = onlyVideo(container).querySelectorAll("track");
    expect(tracks).toHaveLength(1);
    expect(tracks[0]?.getAttribute("src")).toBe(SUBTITLE_SRC);
  });

  it("outside a provider, attaches its own element to its own host and takes it out on unmount without pausing it itself", () => {
    // Asserts: the element's parentElement; the root's player--hosted class; after unmount the element's isConnected and pause's call count.
    const { pause } = stubPlayback();
    const { container, unmount } = render(
      <Player title="Film" streamUrl={STREAM_URL} />,
    );
    const video = onlyVideo(container);
    const root = playerRoot(container);

    expect(video.parentElement, "the element's parent").toBe(ownHost(root));
    expect(root.classList.contains("player--hosted"), "the stage hosted").toBe(
      false,
    );

    unmount();

    expect(video.isConnected, "the element after the unmount").toBe(false);
    expect(pause).not.toHaveBeenCalled();
  });

  it("records the replaced player's unmount sample at its own position before the next URL reloads the element", () => {
    // Asserts: the first player's unmount samples; the element's src and currentTime after the swap.
    stubPlayback();
    const nextUrl = "/stream/next.episode";
    const stoppedAt = 1234.5;
    const onSample = vi.fn<(sample: PlaybackSample) => void>();

    const { container, rerender } = render(
      <SharedVideoProvider>
        <Player
          key="episode-1"
          title="Episode 1"
          streamUrl={STREAM_URL}
          onSample={onSample}
        />
      </SharedVideoProvider>,
    );
    const video = onlyVideo(container);
    stubMedia(video, { duration: SAMPLE_DURATION });
    // A browser's load resets the position as a new src is set; jsdom's
    // leaves an own property alone, so the stub does it.
    Object.defineProperty(video, "currentTime", {
      configurable: true,
      get: () => (video.getAttribute("src") === nextUrl ? 0 : stoppedAt),
    });
    fireEvent.loadedMetadata(video);

    rerender(
      <SharedVideoProvider>
        <Player key="episode-2" title="Episode 2" streamUrl={nextUrl} />
      </SharedVideoProvider>,
    );

    const unmountSamples = onSample.mock.calls
      .map(([sample]) => sample)
      .filter((sample) => sample.reason === "unmount");
    expect(unmountSamples).toEqual([sampleAt("unmount", stoppedAt)]);
    expect(video.getAttribute("src")).toBe(nextUrl);
    expect(video.currentTime, "the reload reset the position").toBe(0);
  });

  /** Props for {@link PresetSharedVideo}. */
  interface PresetSharedVideoProps {
    /** What the previous episode left on the shared element. */
    values: MediaValues;
    /** The player mounted on it. */
    children: ReactNode;
  }

  /**
   * Leaves `values` on the provider's element before its children first
   * render, as the episode before them did, without firing a media event.
   * Rendered above the player, so its render runs first.
   *
   * @param props - See {@link PresetSharedVideoProps}.
   * @returns The children.
   */
  function PresetSharedVideo({
    values,
    children,
  }: PresetSharedVideoProps): ReactElement {
    stubMedia(useSharedVideo(), values);
    return <>{children}</>;
  }

  /**
   * Mounts a player under a provider whose element the previous episode left
   * playing at 1234.5 s of 5400 s with `sound`.
   *
   * @param sound - The element's volume and mute.
   * @returns The player's root.
   */
  function renderOnLeftElement(sound: { volume: number; muted: boolean }) {
    const { container } = render(
      <SharedVideoProvider>
        <PresetSharedVideo
          values={{
            ...sound,
            paused: false,
            currentTime: 1234.5,
            duration: 5400,
          }}
        >
          <Player title="Episode 2" streamUrl="/stream/next.episode" />
        </PresetSharedVideo>
      </SharedVideoProvider>,
    );
    return playerRoot(container);
  }

  it("draws a shared element's mute and volume from its first render, not its position or length", () => {
    // Asserts: the buttons named Unmute and Mute; the Volume slider's value and valuetext; Play; elapsed; Seek max.
    const root = renderOnLeftElement({ volume: 0.4, muted: true });

    expect(screen.getAllByRole("button", { name: "Unmute" })).toHaveLength(1);
    expect(screen.queryByRole("button", { name: "Mute" })).toBeNull();
    // The overlay draws a muted element's level at 0.
    expect(slider("Volume").value).toBe("0");
    expect(slider("Volume").getAttribute("aria-valuetext")).toBe("0%");
    expect(button("Play")).toBeDefined();
    expect(clock(root, "elapsed")).toBe("0:00");
    expect(slider("Seek").max).toBe("0");
  });

  it("draws a shared unmuted element's volume from its first render, not its position or length", () => {
    // Asserts: the buttons named Mute and Unmute; the Volume slider's value and valuetext; elapsed; Seek max.
    const root = renderOnLeftElement({ volume: 0.4, muted: false });

    expect(screen.getAllByRole("button", { name: "Mute" })).toHaveLength(1);
    expect(screen.queryByRole("button", { name: "Unmute" })).toBeNull();
    expect(slider("Volume").value).toBe("0.4");
    expect(slider("Volume").getAttribute("aria-valuetext")).toBe("40%");
    expect(clock(root, "elapsed")).toBe("0:00");
    expect(slider("Seek").max).toBe("0");
  });

  it("clears the stream URL and reloads the element once, after the URL is gone, when the provider unmounts with a player on it", () => {
    // Asserts: the element's src attribute after the unmount; each load() call's element and src at the call.
    stubPlayback();
    const { container, unmount } = render(
      <SharedVideoProvider>
        <Player title="Episode 1" streamUrl="/stream/a.token" />
      </SharedVideoProvider>,
    );
    const video = onlyVideo(container);
    stubCurrentTime(video, 0);
    fireEvent.loadedMetadata(video);

    unmount();

    expect(video.hasAttribute("src"), "the src attribute").toBe(false);
    expect(loads.calls).toEqual([{ element: video, src: null }]);
  });

  it("takes the player's unmount sample at its position before the provider's reload resets it", () => {
    // Asserts: the unmount samples; load()'s call count; the unmount sample's call order against load()'s.
    stubPlayback();
    const onSample = vi.fn<(sample: PlaybackSample) => void>();
    const { container, unmount } = render(
      <SharedVideoProvider>
        <Player
          title="Episode 1"
          streamUrl="/stream/a.token"
          onSample={onSample}
        />
      </SharedVideoProvider>,
    );
    const video = onlyVideo(container);
    stubMedia(video, { duration: SAMPLE_DURATION, currentTime: 754 });
    fireEvent.loadedMetadata(video);

    unmount();

    const unmountCalls = onSample.mock.calls
      .map(([sample], index) => ({
        sample,
        order: onSample.mock.invocationCallOrder[index] ?? Infinity,
      }))
      .filter(({ sample }) => sample.reason === "unmount");
    expect(unmountCalls.map(({ sample }) => sample)).toEqual([
      sampleAt("unmount", 754),
    ]);
    expect(loads.load).toHaveBeenCalledTimes(1);
    const loadOrder = loads.load.mock.invocationCallOrder[0] ?? -Infinity;
    expect(
      unmountCalls[0]?.order,
      "the unmount sample's call order against load()'s",
    ).toBeLessThan(loadOrder);
  });

  it("neither clears nor reloads the element from the provider when one player hands over to the next", () => {
    // Asserts: the src attribute at the first player's unmount sample and after the swap; load()'s call count.
    stubPlayback();
    const nextUrl = "/stream/b.token";
    const seen: { video: HTMLVideoElement | null; srcAtUnmount: unknown[] } = {
      video: null,
      srcAtUnmount: [],
    };
    const onSample = vi.fn((sample: PlaybackSample) => {
      if (sample.reason === "unmount") {
        seen.srcAtUnmount.push(seen.video?.getAttribute("src"));
      }
    });
    const { container, rerender } = render(
      <SharedVideoProvider>
        <Player
          key="episode-1"
          title="Episode 1"
          streamUrl="/stream/a.token"
          onSample={onSample}
        />
      </SharedVideoProvider>,
    );
    const video = onlyVideo(container);
    seen.video = video;
    stubMedia(video, { duration: SAMPLE_DURATION, currentTime: 754 });
    fireEvent.loadedMetadata(video);

    rerender(
      <SharedVideoProvider>
        <Player key="episode-2" title="Episode 2" streamUrl={nextUrl} />
      </SharedVideoProvider>,
    );

    expect(seen.srcAtUnmount, "src at the first player's unmount").toEqual([
      "/stream/a.token",
    ]);
    expect(video.getAttribute("src"), "src after the swap").toBe(nextUrl);
    expect(loads.calls).toEqual([]);
  });
});
