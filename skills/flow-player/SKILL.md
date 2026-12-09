---
name: flow-player
description: Draw a flow as one self-contained HTML page the reader can play or step through - cards in lanes, numbered arrows, a narration line, Play/Step/All controls. Use for a Conveyor Approach whose flow has an order in time, or when asked to explain or visualise a request path, a domain flow, or a current flow against a proposed one.
---

# Flow player

A fixed player that draws a flow from one data object. You fill the data; you do not write layout, arrow or player code.

The reader gets Play (then Pause, then Replay), Step, Back, All (the whole flow), a numbered dot for each step, and a narration line. Right and Left arrow keys step and Escape shows all, once the frame has focus. A click on a card highlights its neighbours and dims the rest.

Use it when the order of the steps is the point: a request through services, a domain flow, a current flow against a proposed one. For a picture with no order (a module map, a data model), a plain diagram is enough.

## Steps

1. Copy `player.html` (next to this file) to the output path. For a Conveyor Approach that is `approach.html` next to `BRIEF.md`; otherwise a name such as `flow.html` in the same folder.
2. Edit only the `FLOW` object at the top of the `<script>`. Leave the CSS and the code below `FLOW` as they are.
3. Embed it in your reply as `![approach](<absolute path>)`. Conveyor shows an `.html` under its home in a sandboxed frame 480px high, with scripts on and the network off, so add no external load (CDN, font, image, fetch).

## FLOW

```js
const FLOW = {
  title: 'How an order is paid',
  lanes: ['What the customer does', 'What the API does', 'Where it is stored'],
  cards: [
    {id: 'pay', lane: 0, row: 0, title: 'Customer taps Pay', text: '...'},
    {id: 'api', lane: 1, row: 0, kind: 'chg', path: 'services/orders/pay.go', text: '...', ask: 'D1: ...?'},
  ],
  arrows: [{from: 'pay', to: 'api', step: 1, label: 'POST /pay'}],
  steps: ['The customer sends the cart and a card token.'],
}
```

- `lanes`: 2 to 4, left to right. A heading says the point (`What we change`, `Why it fails`), not a bare noun.
- `cards`: `lane` and `row` count from 0. Give `path` for a file (shown in monospace) or `title` for anything else. `kind` is `new`, `chg` (changed), or absent for a reused part. `text` is one short sentence. `ask` puts an open decision on the card it affects.
- `arrows`: `from` and `to` are card ids. `kind` is `write` for a database write (label it `WRITE ...` or `INSERT ...`), `read` for a database read (`READ ...`), `fail` for a failure, absent for any other call or send. `label` is the verb or action the arrow carries. `step` says when the arrow appears; arrows that happen together share a step.
- `steps`: one sentence for each step number, in order. It is the narration the reader sees while the step is shown, so say what happens and why, not the arrow label again.

## Make it fit

- At most 3 rows and about 9 cards. The frame is 480px high; more than that scrolls.
- Keep arrows between cards in the same lane or in lanes side by side. An arrow that jumps a lane crosses the cards between.
- At most 2 arrows between the same two cards; they are drawn side by side.
- Keep labels to two or three words. The gap between lanes is about 118px.
- 5 to 8 steps. A longer flow is two flows.

## Check

Open the file in a browser and press Play before you send it. A title that starts with `FLOW error` names an arrow whose card id does not exist or whose `step` has no sentence in `steps`.
