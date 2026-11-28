# Changelog

## Unreleased

- Added `-eq.install` and `-eq.uninstall` flags to install or remove the PipeWire filter-chain equalizer.
- Added an EQ tab (`7` / `eq`):
  - Band gain sliders.
  - True bypass toggle.
  - Output routing.
  - Presets and automatic persistence.
  - `-eq.install` and `-eq.uninstall` flags to install or remove the PipeWire filter-chain equalizer.

## v0.9.0 - 2026-12-02

- Changed the fader knob to a neutral indicator with live metering continuing past the knob.
- Removed the `-meter.look` / `[meter] look` option (`shade` and `dot` meter styles).

## v0.8.0 - 2026-11-28

- Added `[default]` options (`recording`, `outputs`, `inputs`) to configure what appears on the Default tab, showing active recording streams by default.
- Added `[[default.hide]]` rules in `config.toml` to hide matching nodes from the Default tab (`always`, `idle`, `muted`, or `silent`).
- Added device labels on streams showing which output or input they use (shown on playback streams when more than one output is active).
- Grouped recording streams by application.
- Named ALSA plugin streams after their process instead of `"ALSA Playback"` / `"ALSA Capture"`.
- Changed metering to run only for active streams and to read recording levels from their source.
- Fixed `-version` and `-version.info` so they only read command-line flags, ignoring `PIPMIX_VERSION` and invalid config files.

## v0.7.6 - 2026-11-26

- Added `-version` and `-version.info` flags.

## v0.7.5 - 2026-11-20

- Reduced CPU usage and made mouse-drag fader updates smoother.

## v0.7.4 - 2026-11-20

- Improved UI rendering speed and reduced resource usage.

## v0.7.3 - 2026-11-19

- Updated dependencies.

## v0.7.2 - 2026-11-19

- Reduced CPU usage while metering and rendering.

## v0.7.1 - 2026-11-18

- Added live level meters for JACK clients.
- Fixed metering streams to stay at 100% volume at all times.

## v0.7.0 - 2026-11-16

Initial release, exported from private repository:

- PipeWire terminal mixer
- Default overview, playback, recording, device, and card tabs
- On-demand live level meters
- MPRIS track titles and media controls
- Keyboard and mouse controls
- Config file, environment variable, and flag support
