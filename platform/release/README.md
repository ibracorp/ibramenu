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
   two small signature files. They are not secret, and go into the repository.
2. On GitHub, the release build makes the agents again from the same code and compares them with
   those signatures. Only when they fit does it put them in the image and publish it.

So GitHub never needs the key, and nobody who gets into the GitHub account can sign an agent.
Without the key's public half and signatures for exactly that version, the release build stops
before it publishes anything. (Someone in the GitHub account could still publish a bad image of
IBRAMENU itself. What they cannot do is push a program to the servers that agents run on.)

| File | What it is |
|---|---|
| `release/public-key` | The public half of the release key. Built into every agent. One key on a line |
| `release/signatures/VERSION/` | The signatures of that version's agents |
| `release/build-agents.sh` | The one place that says how an agent is built |
| `release/sign.sh` | Signs a version on your computer |
| `release/rehearse.sh` | Goes through a whole release with a throwaway key. Runs with every pull request |
| `release/build-programs.sh` | Builds the packages for installing without Docker, with the signed agents inside |
| `packaging/install.sh` | What people without Docker run. It downloads a package from the release and installs it |
| `packaging/proxmox-install.sh` | What people run in the shell of a Proxmox node. It creates a container and installs a package in it |
| `release/compose.yaml` | What people download to run the image |
| `release/name-in-guide.sh` | Points the guide's download commands at a release that was published |
| `.github/workflows/platform-release.yml` | Builds, checks and publishes the image when a tag is made, and attaches the packages, both installers, `compose.yaml` and the checksums to the release |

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

1. **Wait** until the checks on `v3` are green and nothing else is about to be merged.
2. **Sign** on your own computer, in the newest code:

   ```bash
   cd ibramenu/platform
   git checkout v3 && git pull
   release/sign.sh 3.0.0-preview.1
   ```

   It builds the agents and asks for the private key. Paste the whole line from the password
   manager and press Enter. Nothing is shown and the key is not saved. The script saves the
   signatures on a new branch, `sign-3.0.0-preview.1`, and prints the one command that sends it
   to GitHub. Run that, open the pull request into `v3`, and merge it when its checks pass. The
   checks build the agents again and compare them with your signatures.

   If the script stops, it says why and nothing is signed or pushed. Fix what it names and run
   it again.
3. **Publish** on GitHub: **Releases**, **Draft a new release**.
   - Tag: type `v3.0.0-preview.1` and choose **Create new tag**. Target: **`v3`**, not `main`.
   - Tick **Set as a pre-release**, and leave **Set as the latest release** off, so that 2.5
     stays the latest release.
   - Publish. The tag starts the workflow **Platform release**, which checks the signatures,
     builds and tests the image, and publishes `ghcr.io/ibracorp/ibramenu:3.0.0-preview.1` and
     `:preview`. Watch it under **Actions**. It takes about five minutes: until it is green,
     `:preview` is still the version before, so update your own installation and announce the
     release only after that.
   - A second job, **programs**, builds the packages for installing without Docker and attaches
     them to the release you just published: `ibramenu-VERSION-linux-amd64.tar.gz`, the same
     for `arm64`, `install.sh`, `proxmox-install.sh`, `compose.yaml` and `SHA256SUMS`, which
     lists them all. If it says there is no release for the tag yet, the tag was
     made without a release: publish the release, then run that job again. It never replaces
     files that are already there.
   - When both jobs are green, point the guide at the new version:
     `release/name-in-guide.sh 3.0.0-preview.3`, and open a pull request with what it changed.
     The guide's commands download `install.sh`, `proxmox-install.sh` and `compose.yaml` from a
     release, never from the `v3` branch, so a change to them reaches people only when you
     publish. The script refuses while the release has no files. Until that pull request is
     merged, the guide keeps downloading from the version before, which still works. Make the
     same change to the `README.md` on `main`.
   - Move the lines under "Not released yet" in [CHANGELOG.md](../CHANGELOG.md) under the new
     version, in a pull request, and use them as the release notes.
4. **The first time only,** make the image public: on the organisation's **Packages** page open
   `ibramenu`, **Package settings**, **Change visibility**, **Public**.
5. **Try it** on a machine that has never built IBRAMENU, with the steps in
   [the preview notes](../PREVIEW.md). The foot of every page must show the new version. Try the
   [install script](../docs/install.md#without-docker) once on a machine without Docker too.
   From the next day on, installations of the previous version show a notice about the new one.

IBRAMENU 2.x is not touched by any of this. It reads the file `version` on `main`, and a tag or a
release does not change that.

## When something goes wrong

- **"The program is not the one that was signed"** in the release build: the code of the agent
  changed between signing and the tag. Nothing was published. Delete the tag and the release,
  remove `release/signatures/VERSION` in a pull request, and sign again on the newest `v3`.
- **A version that was published is never replaced.** Fix the problem and publish the next number.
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
