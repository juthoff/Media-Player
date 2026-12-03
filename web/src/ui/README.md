# Shared UI primitives

Small components several screens build on, with no data fetching and no state of their own. The
first is the one every screen that shows a string from outside the app must use.

## What's in here

| Path | |
|---|---|
| `IsolatedText.tsx` | `IsolatedText({ text })`: renders an untrusted string as text inside `<bdi dir="auto">`, isolated and paint-clipped (#370). |
| `IsolatedText.test.tsx` | Markup shown literally, the `bdi` and its style, a pairing code staying outside a Hebrew name's isolate, stacked combining marks, an end-of-ayah mark before digits, an escaped override token in an RTL path, and the empty string. |
| `IsolatedText.stories.tsx` | One story per kind of string above. |
| `IsolatedText.stories.test.tsx` | Renders every story and checks each holds one isolate with the text its story is about. |

## How it works

```
"סלון iPad" ──► <bdi dir="auto" style="unicode-bidi: isolate; display: inline-block;
                                        max-width: 100%; overflow: hidden; contain: paint;
                                        vertical-align: bottom">
                  סלון iPad          (a React text child: never parsed as HTML)
                </bdi> ABCD-1234     (the code keeps its own order outside)
```

`dir="auto"` takes the direction from the string's first strong character, and the isolate keeps
that direction from reordering the text around it. `inline-block` with `max-width`, `overflow:
hidden` and `contain: paint` keeps the glyphs in the string's own box. `vertical-align: bottom`
keeps that box on the line: an inline-block with hidden overflow would otherwise take its baseline
from its bottom edge and ride above the text beside it.

## Design

- **Untrusted server strings must go through `IsolatedText`.** That is `Device.name` on the
  pairing and approval screens, and a scan report's `UnmatchedFile.path` and `reason`, in every
  screen that shows them. The server strips
  explicit bidi controls from a device name and escapes lookalike paths, but it cannot strip the
  Hebrew or Arabic letters a real name holds, and those reorder neighbouring digits and neutrals
  under the Unicode Bidi Algorithm. An approval screen whose pairing code moves next to a crafted
  name is the attack ([#370](https://github.com/juthoff/Media-Player/issues/370),
  [#437](https://github.com/juthoff/Media-Player/issues/437)).
- **Text, never HTML.** The string is a React child, so `<b>` in a name is shown as `<b>`.
- **The style is a React `style` prop.** It is applied through the CSSOM, which the client's
  `style-src 'self'` policy does not block, so no stylesheet is needed for it.
- **Paint containment, not truncation.** A name keeps every character; only what it draws outside
  its box is clipped, so stacked combining marks cannot cover the buttons beside it.

## Not covered here

Where the strings come from and what the server already strips: `naming` and `auth` in
[`../../../server/`](../../../server/). The screens that use this component are in their own
directories.
