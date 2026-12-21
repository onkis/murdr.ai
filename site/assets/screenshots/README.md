# Screenshots

Drop your finished UI captures in this folder and enable each slot in `site/main.js` under `SCREENSHOTS`. Until a slot is enabled, the site displays an Iridescent wireframe placeholder with zero broken image requests.

| Slot key in `site/main.js` | Recommended filename | Target dimensions | Aspect ratio | Section |
|---|---|---|---|---|
| `heroFleet` | `hero-fleet.png` | `1440×900` (or `2880×1800` @2x) | `16:10` | Hero — Agent Fleet overview |
| `workspace` | `chat-workspace.png` | `1440×900` | `16:10` | Tour Tab 1 — Streaming chat & tool calls |
| `workingGroups` | `working-groups.png` | `1440×900` | `16:10` | Tour Tab 2 — Working groups, delegation & board |
| `skillsSchedules` | `contexts-skills.png` | `1440×900` | `16:10` | Tour Tab 3 — Contexts, skills & scheduled tasks |
| `terminal` | `web-terminal.png` | `1440×900` | `16:10` | Tour Tab 4 — Built-in WebSocket root terminal |
| `iosApp` | `ios-app.png` | `1179×2556` (iPhone 15/17 Pro) | `9:19.5` | Tour Tab 5 — Native SwiftUI iOS client |

PNG or WebP both work. Example in `site/main.js`:

```js
const SCREENSHOTS = {
  heroFleet: "assets/screenshots/hero-fleet.png",
  workspace: "assets/screenshots/chat-workspace.png",
  workingGroups: null,
  skillsSchedules: null,
  terminal: null,
  iosApp: null,
}
```
