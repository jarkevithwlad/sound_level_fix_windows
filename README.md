# Sound Level Fix

[RUS README](https://github.com/jarkevithwlad/sound_level_fix_windows/blob/main/README_RU.md)

A small utility for Windows 11 x64 that intercepts hardware volume keys and
replaces the standard Windows step with its own Core Audio volume control.

## Controls

- `Volume Up` — moves up to the next whole percentage.
- `Volume Down` — moves down to the next whole percentage.
- `Ctrl+Volume Up/Down` — adjusts the volume in precise `0.1%` steps.

Normal mode accounts for the current fractional volume. For example:

- up: `0.2% → 1%`, `1% → 2%`, `1.2% → 2%`;
- down: `1.8% → 1%`, `1% → 0%`, `0.8% → 0%`.

The application suppresses key-down, key-up, and auto-repeat events only for
`Volume Up` and `Volume Down`. All other keys continue to Windows unchanged.

## Mute

- Lowering the volume to `0%` enables `Mute`.
- Raising the volume from `0%` while muted sets the new level (`0.1%` with
  `Ctrl`, or `1%` without it) and disables `Mute`.
- The separate hardware `Mute` key is not intercepted.
- A user-selected mute state is preserved while the volume is above zero.

## On-screen indicator

After changing the volume, the application reads the actual level back from the
audio device and displays it:

- as white digits only, without a background or `%` sign;
- in `40px` Segoe UI;
- horizontally centered on the primary screen at `90%` of its height;
- for one second after the latest change.

Further key presses update the value immediately and restart the one-second
timer. The indicator does not take focus, passes clicks through, and never
appears on the taskbar.

## Prebuilt files

After running `build.ps1`, the files are available in the `bin` directory:

- `sound-level-fix.exe` — regular version without a console window;
- `sound-level-fix-debug.exe` — diagnostic version with a console.

The debug build reports the intercepted key, `Ctrl` state, volume before and
after the change, and `Mute` state. Stop it with `Ctrl+C` or by closing its
console window.

Only one instance can run at a time. Administrator privileges are not required,
and the application does not send data over the network.

## Building

Go for Windows x64 is required. From the project directory, run:

```powershell
.\build.ps1
```

The script runs the tests and builds both versions. No third-party Go packages
are used.

## Limitations

- If a vendor driver changes volume directly without delivering
  `Volume Up/Down` to the low-level keyboard hook, a user-mode application cannot
  block that change.
- Some audio devices may quantize fractional levels. The indicator shows the
  value actually reported by the device after the change.
- The standard Windows volume overlay may not appear because normal media-key
  handling is intentionally suppressed.
