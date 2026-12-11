# Changelog — cli

All notable changes to this app are recorded here. Format based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions follow [Semantic Versioning](https://semver.org/) and are tagged `cli-vX.Y.Z`.

## [Unreleased]
### Added
- The `starpath` command with `version`, `completion` (bash, zsh, fish, PowerShell) and `docs` (`docs --json`: every command, flag, exit code and error code, for tools and agents).
- Global flags: `--json`, `--non-interactive`, `--dry-run`, `--timeout`, `--verbose`, `--quiet`, `--profile` (remote profiles arrive in M2) and `--config`.
- With `--json`, stdout holds exactly one JSON document: the result or the error body. Diagnostics go to stderr, with colour only on a terminal and never with `NO_COLOR`. Exit codes follow the published list (`starpath docs`).
### Changed
### Fixed
### Removed
