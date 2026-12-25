# Making a release

A release is four archives (macOS and Linux, each for amd64 and arm64) and `checksums.txt`,
on the releases page of the repository that `repo=` in `install.sh` names. The update inside
Marshal and `install.sh` take them from there. Below, 1.1.0 stands for the version.

## Two decisions that are open

1. **From where is it published?** Marshal 1.0.8, `install.sh` and the update look in `Zen1th53/marshal`.
   - *The code moves there* (`main` gets it): no file changes. The two histories have no common commit:
     `git merge -s ours --allow-unrelated-histories <old main>` on the new code keeps both and needs no force.
     `main` there requires the check "Runtime & Pack Verification", which goes with the old code: change that first.
   - *The code stays elsewhere, only the files go there:* add the secret `RELEASE_TOKEN`, which may write to that
     repository. **First remove the old `release.yml` there: it publishes the old code on any version tag.** Then put
     `install.sh`, the README and the tag there by hand. The tag and its source archive show the old code.
   - *Another repository:* change `repo=` in `install.sh` and the two addresses in
     `internal/install/offer.go`. It has to be public. No 1.0.8 will hear of the release.
2. **Does it go out without the governed edition?** This code has none.
   - *Yes:* nothing changes; the release text says so.
   - *No:* the release waits until that edition is built, and then `release.sh` has to pack it.

## Before

- [ ] Both decisions are made, and the candidate was tried with real engines on macOS and Linux.
- [ ] Everything is committed, and the workflow `tree` is green on this commit.
- [ ] The approved release text is in `docs/releases/1.1.0.md`, the entry in `docs/CHANGELOG.md`, and the README is the approved one.
- [ ] `tools/release-rehearsal.sh 1.1.0 <new folder>` ends with "Nothing was published."
- [ ] `sh install.sh --dry-run` names the right repository.

## The release

- [ ] Do the rest in one sitting: once `install.sh` is on the public `main`, it belongs to the new version.
- [ ] `git tag -a v1.1.0 -m "Marshal v1.1.0"`. Push it only to the repository that holds the code after decision 1;
      look at `git remote -v` first, `origin` can be the public one. `release` then builds and publishes nothing.
- [ ] It is green: start it again by hand, on the tag. On the page: Actions, release, Run workflow,
      the tag v1.1.0, the version 1.1.0, publish "yes". Or:
      `gh workflow run release.yml --ref v1.1.0 -f version=1.1.0 -f publish=yes`
      The button is only there when `release.yml` is on the default branch.
- [ ] It publishes only with that "yes", on the tag of the version and with the text in place. A version
      with a dash, such as 1.1.0-rc.1, becomes a prerelease, which nobody is offered.

What appears: the files in the run, under "release"; after "yes" the release with five files, marked Latest.

## After

- [ ] The releases page shows v1.1.0 as Latest, with five files.
- [ ] `install.sh` puts it on a computer without Marshal, and `marshal version` names 1.1.0 and the commit.
- [ ] A 1.0.8 updates itself to it.

## Taking a bad release back

- `gh release edit v1.0.8 -R <repository> --latest`, then `gh release edit v1.1.0 -R <repository> --prerelease`.
  New installations and updates get 1.0.8 again. It needs tmux, and `install.sh` no longer looks for that.
- Who has 1.1.0 keeps it until there is a 1.1.1, or goes back: `MARSHAL_VERSION=v1.0.8 sh install.sh`.
- Never replace the files of a release, and never use its tag again.

## What a user of 1.0.8 has to do

Deliver an open Auto run, then close Marshal and everything it runs. For Claude Code and Codex install Node.js 22 or
newer with npm. Then `marshal update install`, or `install.sh`.
