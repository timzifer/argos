# argos

<p align="center">
  <img src="docs/images/gopher.png" alt="argos gopher" width="200">
</p>

[![CI](https://github.com/timzifer/argos/actions/workflows/ci.yml/badge.svg)](https://github.com/timzifer/argos/actions/workflows/ci.yml)
[![Go Reference](https://pkg.go.dev/badge/github.com/timzifer/argos.svg)](https://pkg.go.dev/github.com/timzifer/argos)
[![Release](https://img.shields.io/github/v/release/timzifer/argos?sort=semver)](https://github.com/timzifer/argos/releases)
[![Go version](https://img.shields.io/github/go-mod/go-version/timzifer/argos)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

argos tells a Go program when the system goes to sleep and wakes up, when the
displays turn off and on, when the session is locked and unlocked, and when the
screen saver starts and stops. It works on macOS, Windows and Linux, without cgo.

Named after Argos Panoptes, the watchman with a hundred eyes, some of which
were always awake.

```go
w, err := argos.Watch() // every kind the platform supports
if err != nil {
    return err
}
defer w.Close()

for ev := range w.Events() {
    switch ev.Kind {
    case argos.SystemSleep:
        pauseSync()
    case argos.SystemWake, argos.SessionUnlock:
        resumeSync()
    }
}
```

- **Small API:** `Watch(kinds...)`, `Events()`, `Close()`, `Supported(kind)`.
- **`CGO_ENABLED=0`** on every platform.
- **Events of a pair alternate.** argos never reports two `SessionLock` in a
  row, even when the system announces the same change twice.
- **Nothing is dropped, nothing blocks.** Every Watcher has its own queue; a
  slow reader delays only itself, never the system's notification thread.
- **One connection per process.** All Watchers share it; the first `Watch`
  opens it, the last `Close` releases it.

> **Status: pre-release.** The API may change until v1.

## Events

| Kind | macOS | Windows | Linux |
|---|---|---|---|
| `SystemSleep`, `SystemWake` | `NSWorkspaceWillSleep`/`DidWake` | `WM_POWERBROADCAST` (`PBT_APMSUSPEND`, `PBT_APMRESUMEAUTOMATIC`) | logind `PrepareForSleep` |
| `DisplaySleep`, `DisplayWake` | `NSWorkspaceScreensDidSleep`/`DidWake` | `GUID_CONSOLE_DISPLAY_STATE` | GNOME Mutter `PowerSaveMode` |
| `SessionLock`, `SessionUnlock` | `com.apple.screenIsLocked`/`Unlocked`, fast user switching | `WM_WTSSESSION_CHANGE` | logind session `LockedHint` |
| `ScreenSaverStart`, `ScreenSaverStop` | `com.apple.screensaver.didstart`/`didstop` | `SPI_GETSCREENSAVERRUNNING`, polled every 2 s | `org.freedesktop.ScreenSaver`, `org.gnome.ScreenSaver` `ActiveChanged` |

argos reports; it does not hold the system awake. `SystemSleep` arrives
shortly before the machine sleeps, so keep the work it triggers short.

### macOS: the main run loop

The notifications arrive on the main run loop, and a process has only one.
argos does not drive it; [go-macapp](https://github.com/timzifer/go-macapp) decides
who does, so argos works next to a tray icon
([systray](https://github.com/timzifer/systray)), an embedded browser or a
toolkit such as Fyne or Wails, in any order. A program without such a host
hands the main thread to go-macapp:

```go
func init() { runtime.LockOSThread() } // the loop needs the main thread

func main() {
    err := mainthread.Run(ctx, func(ctx context.Context) error {
        w, err := argos.Watch()
        ...
    })
}
```

`Watch` works before the loop runs; events arrive once it does.
Distributed notifications are observed with "deliver immediately", so
background and tray applications, which are almost never the active
application, receive them too.

### Windows

argos runs a hidden top-level window on a thread of its own (message-only
windows do not receive `WM_POWERBROADCAST`). On machines with Modern Standby,
Windows often reports only the displays turning off, not a system sleep.

### Linux

argos listens on D-Bus and skips what is missing: no system bus means no sleep
and lock events, no session bus no screen saver and display events; `Watch`
fails only if neither bus is reachable. Lock events need a screen locker that
sets logind's `LockedHint` (GNOME and KDE Plasma do; other lockers may
not). Display events come from GNOME only.

## Trying it

```sh
CGO_ENABLED=0 go run ./examples/watch   # prints every event until Ctrl-C
```

## Testing

```sh
go test ./...                             # macOS: needs a logged-in session
dbus-run-session -- go test ./...         # Linux: with a session bus
```

The tests post the system's notifications to argos itself (Windows: messages
to its window; macOS: NSWorkspace notifications in-process and distributed
notifications under test names, so no other application sees a fake lock).

## Related modules

Small modules for desktop programs in Go. Each can be used on its own, builds without cgo and is under MIT.

| Module | What |
|---|---|
| [systray](https://github.com/timzifer/systray) | A system tray icon with a menu, for macOS and Windows |
| [keryx](https://github.com/timzifer/keryx) | Desktop notifications |
| [go-macapp](https://github.com/timzifer/go-macapp) | Your program as macOS sees it: `NSApp`, main loop, menus, bundle, start at login |
| [go-mactrust](https://github.com/timzifer/go-mactrust) | Secure Enclave, keychain, socket peers and code signatures on macOS |
| [go-objc](https://github.com/timzifer/go-objc) | The Objective-C runtime: checked binding tables, classes made in Go |

## Contributing

Bug reports and pull requests are welcome, see
[CONTRIBUTING.md](CONTRIBUTING.md). Report security problems privately, see
[SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)
