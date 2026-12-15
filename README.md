# drone-zip

Woodpecker-CI / Drone-CI plugin for creating ZIP archives using [klauspost/compress](https://github.com/klauspost/compress).

<a href="https://github.com/loosheng/drone-zip/actions/workflows/release.yml">
  <img src="https://github.com/loosheng/drone-zip/actions/workflows/release.yml/badge.svg" alt="release status">
</a>
<a href="https://github.com/loosheng/drone-zip/actions/workflows/ci.yml">
  <img src="https://github.com/loosheng/drone-zip/actions/workflows/ci.yml/badge.svg" alt="ci status">
</a>
<a href="https://hub.docker.com/r/lunagod/drone-zip" title="Docker pulls">
  <img src="https://img.shields.io/docker/pulls/lunagod/drone-zip" alt="docker pulls">
</a>

## Use in Woodpecker-CI

```yaml
steps:
  - name: zip
    image: lunagod/drone-zip
    settings:
      input:
        - a.txt
        - a/*.js           # globs are supported
        - a/**/*.js        # recursive glob
        - a/**/*.{js,css}  # brace alternation
        - ./a              # recursively archive directory
      output: release.zip
```

## Use in Drone-CI

Drone CI `1.x` or `2.x`:

```yaml
steps:
  - name: zip
    image: lunagod/drone-zip
    settings:
      input:
        - a.txt
        - a/*.js
        - a/**/*.js
        - a/**/*
        - ./a
      output: release.zip
```

## CLI & Environment Variables

| Flag | Environment Variables | Description |
| --- | --- | --- |
| `--input` | `PLUGIN_INPUT`, `ZIP_INPUT` | File, directory, or glob pattern to pack (repeatable or comma-separated) |
| `--output` | `PLUGIN_OUTPUT`, `ZIP_OUTPUT` | Output ZIP file path (parent directories are created automatically) |
| `--version`, `-v` | — | Print version and exit |

Example:

```bash
drone-zip --input dist --input "README.md,LICENSE" --output release/app.zip
```
