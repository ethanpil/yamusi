# Interface text

Rules for every button, label, message, tooltip, and server error that people can see.

## No text by default

- Add text only if people would get stuck or make a costly mistake without it.
- If a label needs explaining, rename it. Don't add a sentence.
- Never describe what the screen shows, how the software works, or where data came from.
- Show facts as short labels: "FLAC · 96 kHz".
- Say it once. Don't repeat a heading, badge, or number nearby.
- Put details that only some people need in a tooltip or Help.
- Keep warnings about data loss, cost, privacy, and legal limits, but make them short.

**Final check:** delete each piece of text. If the screen still makes sense, leave it out.

## Limits

| Element | Limit | Pattern |
|---|---|---|
| Button, tab, label | 1–3 words, 25 characters | Verb, or verb + object: "Save playlist". Never "OK" |
| Title | 6 words, 40 characters | Noun phrase, sentence case |
| Status or success message | 1–5 words | Past tense: "Playlist saved" |
| Empty state | One short line, plus a button if there's something to do | "No playlists yet" + "New playlist" |
| Description | None by default, 8 words at most | |
| Error | Two short sentences, 18 words | What happened. How to fix it |
| Field error | One short sentence | "Password must be at least 8 characters" |
| Confirmation | Names the action and the consequence | "Delete 3 stations? This can't be undone." with "Delete stations" |

## Voice

- Clear, short, and familiar. Plain words, active voice, "you", sentence case.
- No blame ("invalid"), bare codes ("Error 403"), vague causes ("Something went wrong"), or
  dead ends.
- **Delete** means gone for good. **Remove** means taken off a list.
- Loading says what is happening: "Scanning library…".
- Hide developer tools and terms from regular users.

## Yamusi's words

| Use | Instead of |
|---|---|
| Sign in, Sign out | Log in, Authenticate |
| Zone | Room, output |
| Receiver | Device, unit (except in "Play to every zone on all devices?", chosen by the owner) |
| Group | Link, distribution group |
| Announcement | Clip, message |
| Song | Track, file |
| Station | Stream, channel |
| Settings | Preferences, Options |
| Receiver presets | NetUSB presets |

## Accessibility

- Every control has an explicit name. Icon-only buttons get an `aria-label` that includes the
  object when several look alike: "Remove Paper Moons".
- Never use color alone. Pair it with text or an icon. Contrast is at least 4.5:1.
- Fields have visible labels, not only placeholders.
- 16 words at most per sentence.

Text for developers and administrators, such as logs, command output, and API descriptions,
doesn't need to meet the length limits, but should be as plain.
