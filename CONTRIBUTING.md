# Contributing

## Development

```sh
scripts/dev.sh                                              # run Mayoi Dev with live reload, with its own settings
scripts/test.sh                                             # the tests, cmd/mayoi's over every core, as CI runs them
scripts/test.sh -full                                       # and the tests that start a shell
RUN=TestMerge scripts/test.sh                               # only cmd/mayoi's tests whose names match
sh scripts/lint.sh                                          # gofmt, go vet, staticcheck, CHANGELOG.md, source tests
sh scripts/lint.sh --install-hook                           # run it on each commit and push, and check messages
go test ./...                                               # headless UI tests, one after another
go test -short ./...                                        # skip the tests that start a shell
go test -short -run XXX -bench Frame ./cmd/mayoi            # benchmark an editor frame
scripts/screenshots/shoot.sh                                # redraw the README screenshots
go run ./tools/icongen                                      # redraw resources/icon.png
```

`scripts/screenshots/shoot.sh` takes every feature, in dark and light, into `build/screenshots/raw`, frames them on
gradients in `build/screenshots/framed`, and puts the README's, 1600 pixels wide, in `docs/screenshots`. It needs
macOS, Python with Pillow and `pngquant`. To take one feature's shots, run
`FSHOTS=<dir> go test -run TestFeatColumns ./cmd/mayoi`.

## Pull requests

Describe a pull request with the headings of [the template](.github/pull_request_template.md).

## Releasing

Write the release notes under `## Unreleased` in `CHANGELOG.md`, as [AGENTS.md](AGENTS.md) describes, and commit them, then:

```sh
scripts/bump.sh patch    # or minor, major, or a version such as 0.2.0
```

It sets the version in `mygo.json`, renames `## Unreleased` to `## <version>` in `CHANGELOG.md`, commits and tags `v<version>`, and after asking pushes `main` and the tag.

The [Release workflow](.github/workflows/release.yml) runs only when started by hand (Actions → Release → Run
workflow, or `gh workflow run release.yml`), never on a push. It builds Windows (amd64), packs the build folder into
`mayoi-windows-amd64.zip`, and uploads it to the release of the tag you type in the form, or `v<version>` from
`mygo.json` when left empty, publishing the release last.

Pull `main` after a release before running `scripts/bump.sh` again; the workflow commits the updated cask.
Using the source repository as the tap avoids a second repository and publishing credential, but tapping
clones the source tree and its history, and `brew update` fetches later source commits too.
