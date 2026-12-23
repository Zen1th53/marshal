# The showroom

The Board's real page, running without Marshal from recorded frames. It is for
looking at a change to the page in every state, and for showing it to somebody.

    tools/showroom-export.sh /tmp/showroom
    open /tmp/showroom/index.html

For a phone, or to send it in a message, the same as one file:

    tools/showroom-export.sh --single /tmp/showroom.html

The folder needs nothing else: open it as a file or put it on any static
server. The small label in the corner shows a state, plays a sequence and slows
it down. The page itself works as well: send a message, answer the card, change
the model, merge.

`index.html?state=permission` opens a state, `?play=answer` plays a sequence,
and `&bare` hides the label, for pictures. `&step=2` stops at one step of a
state, `&theme=light` picks the colours, and `&do=` walks there: `click
<selector>`, `press <name of a button>`, `type <selector> = <words>`, `key
<name>` and `wait <ms>`, with `;` between them.

Two variants are for comparing: `&sections=icons` keeps the sections' icons in
sight, `&living=everywhere` shows the particles while Marshal works, too. The
label switches both.

A section opened from the M shows its own recorded scene (`homes` in
`showroom.js`); going back brings the conversation as it was left.

The product never contains this folder: the Board embeds only the files beside
it. `showroom.js` answers the page's requests in place of the Board's server.

## Adding a state

1. Add a scene to `showPlays` or `showStates` in `showroom_test.go`. The frames
   come from the Board's real server, so a state shows what Marshal would send.
   Names, words and results in it are invented.
2. Record the frames:

       MARSHAL_SHOWROOM_OUT="$PWD/internal/webboard/page/showroom/states" \
         go test -run 'TestShowroomFrames$' ./internal/webboard

3. Give it a place in `order.json`. If an answer should lead to it, add a line
   to `follows` at the top of `showroom.js`.
4. Export and look.

A scene is `{id, title, group, base, steps, outputs, details, diffs, workers}`.
The first step holds a whole frame, a later step only the parts that changed;
`at` is in milliseconds from the start. The recorded clock is moved to now.
