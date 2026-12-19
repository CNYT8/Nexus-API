# New API Electron Desktop App

This directory contains the Electron wrapper for New API, providing a native desktop application with system tray support for Windows, macOS, and Linux.

## Prerequisites

### Backend binary

Place a release binary for this OS and architecture in the repository root as `new-api` (`new-api.exe` on Windows), or run `make build-backend` there. Source builds require Go, Bun, Bash, GNU Make, a C compiler and Rust 1.88.0 via rustup. On Windows x64 use MINGW64 (MSVCRT) with `x86_64-pc-windows-gnu`.

### Electron dependencies

```bash
cd electron
npm ci
```

## Development

Start the backend and frontend development servers from the repository root (`make start-backend` and `make dev-web`), then in another terminal:

```bash
cd electron
npm run dev-app
```

Development mode connects to the existing servers. To run the wrapper with a compiled backend instead, use `npm run start-app`.

## Building for Production

### Quick Build

To build both frontends, the native backend, and the installer for the current host, run from the repository root:

```bash
bash electron/build.sh
```

To **package an existing matching backend** without rebuilding it, run `npm ci` then `npm run build` in this directory.

### Build Output
- Built applications are in `electron/dist/`
- macOS: `.dmg` (installer) and `.zip` (portable)
- Windows: `.exe` (installer) and portable exe
- Linux: `.AppImage` and `.deb`

## Configuration

### Port
Default port is 3000. To change, edit `main.js`:
```javascript
const PORT = 3000; // Change to desired port
```

### Database Location
- **Development**: `../data/new-api.db` (project directory)
- **Production**:
  - macOS: `~/Library/Application Support/New API/data/`
  - Windows: `%APPDATA%/New API/data/`
  - Linux: `~/.config/New API/data/`
