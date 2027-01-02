# Releasing IBRAMENU 3.0

For whoever publishes IBRAMENU. Testers want [the preview notes](../PREVIEW.md) instead.

## How it fits together

Agents on Linux servers only update themselves to a program that was signed with the project's
**release key**. Whoever holds the private half of that key can replace the agent on every server
that allows updates, so it is kept **offline, in the publisher's password manager**. It is never
on GitHub, never in a pull request, an issue or a chat, and never on an IBRAMENU server.

The published image still has to contain signed agents. That works because the agents build the
same on every computer, byte for byte:

1. On your own computer, `release/sign.sh` builds the agents and signs them with the key. Out come
   a few lines to paste: the version, the commit that was signed, and one signature for each kind
   of processor. They are not secret, and go into the repository.
2. On GitHub, the release build makes the agents again from that commit and compares them with
   those signatures. Only when they fit does it put them in the image and the packages.

So GitHub never needs the key, and nobody who gets into the GitHub account can sign an agent.
Without the key's public half and signatures for exactly that version, the release build stops
before it makes anything. (Someone in the GitHub account could still publish a bad image of
IBRAMENU itself. What they cannot do is push a program to the servers that agents run on.)

A release is **drafted before it is published**. GitHub builds the image and the packages, tests
them, and puts everything into a draft release that only the maintainers see. Nothing has a name
that people pull or download until you press **Publish release**, and that press only puts names
on what was built and tested already.

| File | What it is |
|---|---|
| `release/public-key` | The public half of the release key. Built into every agent. One key on a line |
| `release/signatures/VERSION/` | The signatures of that version's agents, and `commit`, which names the commit that was signed |
| `release/build-agents.sh` | The one place that says how an agent is built |
| `release/sign.sh` | Signs a version on your computer, and prints the lines to paste |
| `release/take-signatures.sh` | Turns the pasted lines into `release/signatures/VERSION/`, after checking them |
| `release/check-signatures.sh` | Builds the agents from the signed commit and checks the signatures. Runs with every pull request |
| `release/waiting.sh` | Lists the versions that are signed and not published |
| `release/name-commit.sh` | Makes sure that a branch points at the signed commit, which GitHub asks for |
| `release/notes.sh` | Takes the release notes of a version out of the changelog |
| `release/image-tags.sh` | Says which names the image of a version gets |
| `release/test-scripts.sh` | Tests the scripts above with a throwaway key. Runs with every pull request |
| `release/rehearse.sh` | Goes through a whole release with a throwaway key. Runs with every pull request |
| `release/rehearse-upgrade.sh` | Updates from the release before to the new one and back, with a real agent. Runs with every pull request and before every draft |
| `release/build-programs.sh` | Builds the packages for installing without Docker, with the signed agents inside |
| `packaging/install.sh` | What people without Docker run. It downloads a package from the release and installs it |
| `packaging/proxmox-install.sh` | What people run in the shell of a Proxmox node. It creates a container and installs a package in it |
| `release/compose.yaml` | What people download to run the image |
| `release/name-in-guide.sh` | Points the guide's download commands at a release that was published |
| `.github/workflows/platform-release-draft.yml` | Builds, tests and drafts a release when signatures with a `commit` are merged into `v3` |
| `.github/workflows/platform-release-names.yml` | Puts the names on the image when the draft is published |
| `.github/workflows/platform-release.yml` | The older way: builds and publishes when a tag is made. Kept until one release has gone out the new way |

## Once: make the release key

On a Linux machine of your own, such as a Debian container. You need `git` and Go 1.21 or newer
(the right version of Go for the build is fetched by itself):

```bash
curl -fsSLO https://go.dev/dl/go1.27.5.linux-amd64.tar.gz
sudo tar -C /usr/local -xzf go1.27.5.linux-amd64.tar.gz
export PATH="$PATH:/usr/local/go/bin"      # add this line to ~/.profile too

git clone --branch v3 https://github.com/ibracorp/ibramenu.git
cd ibramenu/platform
```

Tell git who you are, once on this machine. Without it git cannot save anything. Replace
`YOUR-GITHUB-NAME` in both lines with your GitHub user name. The address is one that GitHub gives
every account, so your real one stays private:

```bash
git config --global user.name "YOUR-GITHUB-NAME"
git config --global user.email "YOUR-GITHUB-NAME@users.noreply.github.com"
```

Now make the key:

```bash
go run ./cmd/ibramenu-release keygen - release/public-key
```

It shows one line, the **private key**, and saves the public half in `release/public-key` by
itself. There is nothing to type or copy into that file.

1. Copy the private line into your password manager, as a secure note named for example
   "IBRAMENU release key". Dashlane: **Secure Notes**, **Add new**. Check that the note holds the
   whole line: it starts with `PRIVATE-ibramenu-release-key:` and ends in `=`.
2. Clear what the terminal and the clipboard still remember: run `clear`, close the terminal
   window, and copy any other word. On Windows, also clear the clipboard history under
   Settings, System, Clipboard, if it is on.
3. Check what will go to GitHub. This must show one short line that does **not** contain the
   word `PRIVATE`:

   ```bash
   cat release/public-key
   ```

Then send the public half to GitHub. Run this as one block: each line only runs when the one
before it worked, so nothing is pushed if a step fails.

```bash
git switch -c release-key 2>/dev/null || git switch release-key
git add release/public-key &&
  git commit -m "Add the public half of the release key" &&
  git push -u origin release-key
```

Then open a pull request from `release-key` into `v3`.

- **"Please tell me who you are":** the two `git config` lines above were skipped. Run them, then
  the block again.
- **"release/public-key exists already":** a key was made before. If its private line is in your
  password manager, carry on with step 3. If it is not, that key is lost: delete the file with
  `rm release/public-key` and make the key again.
- The halves cannot be mixed up by accident: the build refuses a file that holds a private key.

The key cannot be recovered. If the note is lost and there is no spare key, agents that are
installed never update themselves again, and each has to be removed and added once with a new
key. Keep the note in a password manager that is backed up, and make a spare.

## Once: make a spare key

A spare is a second release key whose public half is built into the agents beside the first.
Agents accept a release signed with either one. If the first key is ever lost, the next release
is simply signed with the spare, and no server has to be visited. If the first key leaks, the
spare is already trusted everywhere, so the leaked one can be dropped one release sooner.

It only helps agents that were built after it was added, so add it **before** signing the
release you want it in. Nothing about signing changes: you keep signing with the first key.

On the machine from "make the release key", in the newest code:

```bash
cd ibramenu/platform
git checkout v3 && git pull
go run ./cmd/ibramenu-release spare release/public-key
```

It shows one line, the **private half of the spare**, and adds the public half to
`release/public-key` below the first key. Then:

1. Keep the private line **somewhere else than the first key**. A spare in the same password
   manager is lost or stolen together with the first. Good places: a second password manager,
   or a printed page in a safe place at home. It starts with `PRIVATE-ibramenu-release-key:` and
   ends in `=`.
2. Clear the terminal and the clipboard, as for the first key.
3. Check what will go to GitHub. This must show two key lines and a comment, and **not** the
   word `PRIVATE`:

   ```bash
   cat release/public-key
   ```

4. Send it to GitHub and open a pull request from `spare-key` into `v3`:

   ```bash
   git switch -c spare-key &&
     git add release/public-key &&
     git commit -m "Add the public half of a spare release key" &&
     git push -u origin spare-key
   ```

The pull request waits for your own approval, like every change to the release files. Merge it
before you sign the next release: signatures are made over the agent programs, and the keys are
part of them, so a version signed before the merge would no longer fit.

The command refuses to run when the file already holds two keys.

## Each release

Previews are numbered `3.0.0-preview.1`, `3.0.0-preview.2` and so on. An agent takes a preview
with a higher number, and later `3.0.0` itself, and never goes back.

1. **Choose the commit.** The checks on `v3` are green, and the changelog has what the version
   holds. The release is built from the commit you sign, not from whatever `v3` holds later, so
   work on `v3` can go on while you sign, test and publish.
2. **Sign** on your own computer, in that code:

   ```bash
   cd ibramenu/platform
   git checkout v3 && git pull
   release/sign.sh 3.0.0-preview.3
   ```

   It lists the files of the agent that changed since the release before, builds the agents and
   asks for the private key. Paste the whole line from the password manager and press Enter.
   Nothing is shown and the key is not saved. It then prints four lines between two rows of
   dashes: the version, the commit and two signatures. Nothing is saved, committed or pushed, so
   there is no GitHub sign-in and no git name to set up.

   If the script stops, it says why and nothing is signed. Fix what it names and run it again.
3. **Paste the four lines** to whoever prepares the pull request, for example into the project
   chat. They are not secret. Check first that none of them holds the word `PRIVATE`.
   `release/take-signatures.sh` reads them, builds the agents from that commit again, and only
   when the signatures fit writes `release/signatures/3.0.0-preview.3/`. That folder goes into a
   pull request into `v3`.
4. **Approve that pull request** with the "Owner approval" check, and merge it. The merge starts
   **Platform release draft** under **Actions**, which takes about fifteen minutes:
   - it stops unless the signed commit is on `v3` and "Platform checks" passed there,
   - it builds the agents again and stops unless your signatures fit them,
   - it builds the image for both kinds of processor and pushes it **without a name**, then pulls
     that exact image back and tests it,
   - it runs the update from the release before (its published image, with a real agent) to the
     new image: the data opens, sign-in survives, **Update all agents** brings the agent to the
     new version, and the way back from [the guide](../docs/update.md#go-back-to-the-version-before) works,
   - it builds the packages, installs one and removes it,
   - it makes a **draft release** with the notes from [CHANGELOG.md](../CHANGELOG.md) and every
     file: both packages, `install.sh`, `proxmox-install.sh`, `compose.yaml`, `SHA256SUMS`, the
     two signatures and `image-digest.txt`, which names the image.

   The run's summary shows the image and how to try exactly that image on your own installation
   before anything is public.
5. **Publish.** Open the draft under **Releases** and read it. For a preview, **Set as a
   pre-release** is ticked already: leave **Set as the latest release** off. Press **Publish
   release**. That makes the tag, on the commit you signed, and starts **Platform release
   names**, which checks the image once more and puts its names on it:
   `ghcr.io/ibracorp/ibramenu:3.0.0-preview.3` and `:preview`. It takes about two minutes and
   builds nothing. Until it is green, `:preview` is still the version before.
6. **Afterwards,** in one pull request into `v3`: `release/name-in-guide.sh 3.0.0-preview.3`
   points the guide's download commands at the new version (it refuses while the release has no
   files), and the lines under "Not released yet" in the changelog move under a heading with the
   version. Make the same change to the download command in the `README.md` on `main`.
7. **Try it** on a machine that has never built IBRAMENU, with the steps in
   [the preview notes](../PREVIEW.md). The foot of every page must show the new version. From
   the next day on, installations of the previous version show a notice about the new one.
8. **Update the public demo,** once "Platform release names" is green and before you announce
   the release. The demo does not update itself: it runs the version it last pulled. On the
   machine that runs it, in the folder with its Compose file:

   ```bash
   docker compose pull && docker compose up -d
   ```

   Demos that are running end, and visitors start a fresh one. Then open the demo in a browser
   and check that the foot of the page shows the new version.
   [Update, stop and remove it](../docs/public-demo.md#update-stop-and-remove-it)

**The first time only,** make the image public: on the organisation's **Packages** page open
`ibramenu`, **Package settings**, **Change visibility**, **Public**.

**Worth turning on once a release has gone out this way:** under **Settings**, **General**,
**Releases**, "Enable release immutability". A published release can then no longer get other
files or another tag. The older way below attaches its files after publishing, so it stops
working with that setting.

### The older way, by a tag

Up to `3.0.0-preview.2` a release was made the other way round: signatures without a `commit`
file were merged, a release with a new tag was published by hand, and the tag started
**Platform release**, which built and published the image and attached the packages a few
minutes later. That still works for a preview whose signature folder has no `commit` file, and
is there as a fallback. It can't publish `3.0.0`, and it is removed once a release has gone out
as a draft first.

## The day of 3.0.0

What exists for it, and what is still a decision.

- **The version.** `release/sign.sh 3.0.0` and the draft work as for a preview. The draft is not
  a pre-release. Tick **Set as the latest release** when you publish it, if 3.0.0 is to be what
  GitHub shows first and what `releases/latest` leads to: that is the owner's choice on the day.
- **The image's names.** `3.0.0`, `3.0`, `3`, `latest` and `preview`. `preview` follows every
  release, so people who installed a preview arrive at 3.0.0 with the update they know, and the
  notice in their installation tells them. No name ever moves back to an older version: 3.0.1
  published after 3.1.0 gets only `3.0.1` and `3.0` (`release/image-tags.sh`, tested in
  `release/test-scripts.sh`).
- **`release/compose.yaml`** follows `:preview` today. In the pull request before 3.0.0 is
  signed, change its default to `:3`, so that new installs get full releases only, and say in
  the guide how to follow previews.
- **The guide's download commands** already take a full version (`release/name-in-guide.sh`,
  `go test ./docs`), and so do `packaging/install.sh`, which prefers a full release over a
  preview once there is one, and the update notice.
- **Not decided: which branch holds what.** Today `main` holds IBRAMENU 2, and its updater
  `ibraupdate` follows `main`. If 3.0 moves to `main` on the day, every IBRAMENU 2 install that
  updates gets a folder it can't run. The safe order is: give IBRAMENU 2 a branch of its own
  (for example `2.x`), publish a 2.x release whose updater follows that branch, wait until
  installs have taken it, and only then move 3.0 to `main`. Or leave both where they are and
  only change GitHub's default branch. The owner decides, and either way it is a change on
  `main` with its own pull requests.
- **When 3.0 moves,** the workflows that say so in their first lines change with it:
  `catalogue-weekly.yml` and `security-scan.yml` (take out `ref: v3`), the `branches: [v3]` of
  `platform.yml` and `platform-release-draft.yml`, the check that a signed commit is on `v3`,
  and the links from the program into the guide (`blob/v3/`).

IBRAMENU 2.x is not touched by any of this. It reads the file `version` on `main`, and a tag or a
release does not change that.

## When something goes wrong

- **The draft run failed.** Nothing is public: no tag, no name on an image, no release that
  anyone but the maintainers can see. Read which step stopped under **Actions**. If GitHub had a
  bad moment, run the failed job again. If the fault was in the workflow or in a script of
  `release/`, the fix also changes the line "Started again" at the top of
  `.github/workflows/platform-release-draft.yml`: a change to that file starts the draft again
  when it is merged into `v3`. (GitHub has no "Run workflow" button for it, because the workflow
  is not in `main`.) That needs no new signature, because the release is still built from the
  commit that was signed. If the code of IBRAMENU itself has to change,
  merge the fix, sign again at the new commit with the same version, and merge the new
  signatures: the draft is made again. A version number is only used up once its release is
  published.
- **"No branch points at the commit":** GitHub refuses a release that a workflow makes on a
  commit when that commit changes a workflow file and no branch or tag points at it. `v3` moves
  on after signing, so the draft workflow makes the branch `release-VERSION` at the signed commit
  before it builds anything. If GitHub does not let it, the run stops in its first minute and
  shows the one command that makes the branch; run it, then run the failed job again. The
  branch can be deleted once the release is published. This is what stopped the second try of
  3.0.0-preview.3, at its very last step.
- **Every run of the draft builds a new image.** The draft's notes and `image-digest.txt` name
  the image of that run, so try the image that the draft you publish names, not one from an
  earlier run.
- **Signed the wrong commit, or a fix has to go in before publishing:** sign again, as above.
  The newest signatures replace the older ones and the older draft.
- **"The program is not the one that was signed":** the signatures don't belong to the commit
  they name, or the lines were damaged on the way. Paste them again, or sign again.
- **A version that was published is never replaced.** Its tag can't be moved or deleted. Fix the
  problem and publish the next number.
- **The key is lost** (the note is gone): if a spare key was built into the agents that people
  run, sign the next release with the spare, exactly as always: `release/sign.sh` accepts any
  key whose public half is in `release/public-key`. Afterwards make a new spare, and remove the
  lost key's line one release later. Agents from before the spare was added can't take that
  release by themselves: they are replaced once by hand, with the command in
  [the guide](../docs/linux-servers.md#update-the-agent).
- **The key may have leaked** (pasted somewhere, a stolen laptop with the note open): with a
  spare key in the agents, sign the next release with the spare and remove the leaked key's line
  in the same release, so that agents which take it stop trusting the leaked key at once. Then
  make a new spare. Without a spare: make a new key, add its public half as a second line in
  `release/public-key`, and publish a release signed with the **old** key. Agents that take it
  then trust both. From the release after that, sign with the new key, and one release later
  remove the old line. Tell users, because a leaked key
  stays good for agents that have not updated.
