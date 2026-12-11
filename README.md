# desk-display

An old Nokia Lumia 635 (Windows Phone 8.1, IE11 Mobile) as a desk smart display.
A small Go server on a Raspberry Pi renders the screens. The phone just opens a
web page, polls the server and sends taps back.

## Screens

Swipe left or right to change screens. The display stays on the screen you
choose; rotation is off unless `DESK_ROTATE_SECONDS` is set.

| # | Screen | Shows | Data from |
|---|---|---|---|
| 1 | Weather | Four cities: local time, current conditions, 7-day highs and lows. Tap a city for the next 24 hours, hour by hour (temperature and rain chance); tap again to go back | Open-Meteo |
| 2 | Focus | Left: flip clock, or a pomodoro timer (tap CLOCK / POMODORO). Right: to-do list | Vikunja |
| 3 | Moon base | The homelab as a little moon base | moon-base |
| 4 | Homelab | Host, drives, apps and volumes | moon-base |
| 5 | AI jobs | Model-hub job counts, endpoints, failures, backlog | model-hub |

### To-do list (Vikunja)

The focus screen's right half lists your open Vikunja tasks.

- **Tabs:** **All** (every project) first, then one tab per project you have
  starred as a favourite in Vikunja. Star or unstar a project in Vikunja to
  add or remove its tab.
- **Order:** soonest due first. Overdue tasks are red, today's are yellow.
  Tasks with no due date come last.
- **Tick off:** tap a task's box to mark it done in Vikunja.
  - It stays struck through for 6 seconds; tap again to undo.
  - Repeating tasks come back with their next due date, as in Vikunja.
- **Scrolling:** drag the list up and down. A sideways swipe still changes
  screens.
- **Sync:** the server checks Vikunja every 30 seconds.

Vikunja needs an API token (see [Setup](#setup)). Without one, the pane says
"Vikunja isn't connected yet".

### AI jobs (model-hub)

Shows the last 24 hours of AI jobs from model-hub:

- **Counts:** ran, failed, running.
- **Status:** whether the PC is awake and which model it has loaded, and
  whether Claude is set up.
- **Failures:** up to three unresolved ones, each with **LOCAL** and
  **CLOUD** rerun buttons.
- **Backlog:** a **RUN NOW** card when captures are waiting.

When model-hub can't be reached, the screen says so quietly. If it has shown
data before, it keeps that data and marks how old it is. The API contract
lives in `plans/model-hub-desk-handoff.md`, outside this repo.

Set `DESK_MODELHUB=off` to hide the screen.

## Settings

The server reads environment variables. On the Pi they live in `desk.env`
(see [Setup](#setup)).

| Variable | Default | Meaning |
|---|---|---|
| `DESK_ADDR` | `:8100` | Address to listen on |
| `DESK_CONFIG` | built-in | JSON file with weather `units` (`fahrenheit` or `celsius`) and `cities` (`name`, `lat`, `lon`) |
| `DESK_ROTATE_SECONDS` | off | Rotate screens every N seconds (minimum 5) |
| `DESK_MOONBASE` | `http://10.43.77.77:8080/api/status` | moon-base status API; `off` hides screens 3 and 4 |
| `DESK_VIKUNJA` | `http://127.0.0.1:30456` | Vikunja base URL; `off` turns the to-do list off |
| `DESK_VIKUNJA_TOKEN` | none | Vikunja API token; required for the real list |
| `DESK_MODELHUB` | `http://10.43.77.79:8080` | model-hub base URL; `off` hides the AI screen |
| `DESK_MODELHUB_TOKEN` | none | The desk display's model-hub token |

**Tokens** stay on the server. The phone only talks to desk-display, which
makes the calls to Vikunja and model-hub on its behalf.

**Sample data:** `DESK_MOONBASE`, `DESK_VIKUNJA` and `DESK_MODELHUB` all
accept `file:<path>`, which reads a local JSON file instead of the live
service. Samples are in `app/testdata/`.

- In sample mode, the AI and to-do screens show a **SAMPLE** label.
- Their buttons play out locally (reruns go queued, running, done), so they
  can be tried without touching anything real.

## Setup

### Install on the Pi

The repo itself is the app folder: `~/apps/desk-display`. The program is
built there, and `desk.env` and the log sit at its root, git-ignored.

1. **Install Go** (1.27, arm64) to `/usr/local/go`.
2. **Clone.**
   `git clone https://github.com/shane-lockhoof07/desk-display.git ~/apps/desk-display`
3. **Create the settings file.** Copy `deploy/desk.env.example` to
   `~/apps/desk-display/desk.env`, fill it in, and run `chmod 600 desk.env`,
   because it holds tokens.
4. **Build and start.** `./deploy/update.sh`

### Update

Push from your PC, then on the Pi run:

```sh
~/apps/desk-display/deploy/update.sh
```

It pulls, runs the tests, builds and restarts the server in a tmux session
called `desk-display`. If any step fails, the running server is left alone.
After changing only `desk.env`, run `./deploy/start.sh` instead. Logs go to
`desk-display.log`.

To test on your PC, run `go test ./...` in `app/`.

### Connect Vikunja

1. **Create a token.** In Vikunja, go to **Settings → API Tokens** and create
   a token, for example "desk-display", with:
   - projects: read
   - tasks: read and update
2. **Add it to `desk.env`.** Set `DESK_VIKUNJA_TOKEN=<token>` and remove any
   `DESK_VIKUNJA=file:...` line.
3. **Restart.** Run `./deploy/start.sh`.
4. **Choose the tabs.** Star the projects you want as tabs.

### Connect model-hub

Once model-hub is deployed:

1. Set `DESK_MODELHUB_TOKEN` in `desk.env` and remove any
   `DESK_MODELHUB=file:...` line.
2. Run `./deploy/start.sh`.

### On the phone

1. Open `http://<pi-address>:8100/display` in IE.
2. Tap once to go full screen. The same tap also unlocks sound for the
   pomodoro chime.

When new page code is deployed, the page reloads by itself. That drops full
screen, so tap again.

## Server endpoints

| Endpoint | Purpose |
|---|---|
| `GET /display` | The page the phone opens |
| `GET /api/display` | Current screen (polled by the phone) |
| `POST /api/action` | Taps and swipes, e.g. `{"action": "next"}`, `weather-open:<n>`, `todo-done:<id>`, `ai-rerun-local:<id>` |
| `GET /api/preview?screen=weather\|focus\|moon\|lab\|ai` | Render a screen without changing what the phone shows |
| `GET /api/status` | Poll history and the sizes the phone reports, for debugging |
| `GET /healthz` | Liveness |

`/api/action` has no authentication. Keep the server on your LAN or
tailnet.

## Phone limits worth knowing

IE11 Mobile shapes much of the code:

- **JavaScript:** ES5 only, so no arrow functions, `let`/`const`, template
  literals, `fetch` or Promises.
- **Layout:** sizes use `rem`, which the page sets to 1% of the window
  height, because `vh` units break in full screen.
- **Sound:** MP3 works but WAV doesn't, and only after a tap.
- **Caching:** IE caches XHR responses aggressively, so every response is
  sent with `no-store`.
