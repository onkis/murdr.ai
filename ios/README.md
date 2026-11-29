# Tiga Bot for iOS

A native iPhone client for a tiga-bot server: sign in, pick an agent, and chat
with it, with replies streaming in as they are written.

SwiftUI, iOS 17+, Swift 6, no third-party packages.

## What it does

- Sign in with your email and the code the server sends (the same flow as the
  web login page).
- List your agents (agent admins can switch between Mine and Everyone), with
  status and today's credit use.
- Open a thread or start a new one, send prompts, watch the reply stream, and
  stop a run.

Not in this version: Google/Microsoft sign-in, the terminal, sending or
downloading files, scheduled tasks, memory, skills, and the admin pages. Use
the web app for those.

## Run it

Open `TigaBot.xcodeproj` and run the `TigaBot` scheme on a simulator.

Against a local dev server (`make dev` in the repo root):

1. On the login screen enter `http://localhost:3000` as the server and the
   email of an existing user.
2. A dev server prints the login code instead of emailing it. Read it with
   `make logs` (look for `login code for <email>`).

The server field can be pre-filled from the command line:

    xcrun simctl launch booted ai.tiga.TigaBot -api.baseURL http://localhost:3000

Plain `http` only works for localhost, `.local` and LAN addresses; any other
server must be `https`.

## Tests

    xcodebuild -project TigaBot.xcodeproj -scheme TigaBot \
      -destination 'platform=iOS Simulator,name=<a simulator>' test

The tests need no server. They cover the sign-in response mapping, the
session cookie, the stream parser, turn grouping, and JSON decoding.

## How sign-in works

tiga-bot has no token API: it authenticates people with a server-side session
and a `tiga_bot_session` cookie. The app posts to the same two endpoints as the
web login form (`POST /auth/login`, `POST /auth/enter-code`) and reads the
result from the status code (see `Networking/LoginService.swift`). The cookie is
stored in the Keychain and attached to each request; it lasts 30 days. A 401
from any request signs the app out.

## Project file

`TigaBot.xcodeproj` is generated from `project.yml` with
[XcodeGen](https://github.com/yonaskolb/XcodeGen) and checked in. After adding
or removing a source file:

    brew install xcodegen && xcodegen generate

## Layout

    TigaBot/
      Networking/   session, sign-in, API client, event stream
      Models/       JSON types and the transcript (rows grouped into turns)
      Features/     Auth, Agents (list + chat), Account
      Design/       colours, type, shared components
    TigaBotTests/   unit tests
    Config/         Info.plist additions
