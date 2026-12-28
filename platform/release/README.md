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
| `release/compose.yaml` | What testers download to run the image |
| `.github/workflows/platform-release.yml` | Builds, checks and publishes the image when a tag is made |

## Once: make the release key

On a Linux machine of your own, such as a Debian container. You need `git` and Go 1.21 or newer
(the right version of Go for the build is fetched by itself):

```bash
curl -fsSLO https://go.dev/dl/go1.27.5.linux-amd64.tar.gz
sudo tar -C /usr/local -xzf go1.27.5.linux-amd64.tar.gz
export PATH="$PATH:/usr/local/go/bin"      # add this line to ~/.profile too

git clone --branch v3 https://github.com/ibracorp/ibramenu.git
cd ibramenu/platform
go run ./cmd/ibramenu-release keygen -
```

It shows two lines and saves nothing.

1. **Private key:** copy the line into your password manager, as a secure note named for example
   "IBRAMENU release key". Dashlane: **Secure Notes**, **Add new**. Check that the note holds the
   whole line, 44 characters ending in `=`.
2. **Public key:** put the line in a new file, `release/public-key`. It is not a secret.
3. Clear what the terminal and the clipboard still remember: run `clear`, close the terminal
   window, and copy any other word. On Windows, also clear the clipboard history under
   Settings, System, Clipboard, if it is on.

```bash
echo 'THE PUBLIC KEY' > release/public-key
git checkout -b release-key
git add release/public-key && git commit -m "Add the public half of the release key"
git push -u origin release-key        # then open a pull request into v3
```

The key cannot be recovered. If the note is lost, agents that are installed never update
themselves again, and each has to be removed and added once with a new key. Keep the note in a
password manager that is backed up.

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

   It builds the agents and asks for the private key. Paste it from the password manager and
   press Enter. Nothing is shown and the key is not saved. Then follow the three `git` lines it
   prints, open the pull request into `v3`, and merge it when its checks pass. The checks build
   the agents again and compare them with your signatures.
3. **Publish** on GitHub: **Releases**, **Draft a new release**.
   - Tag: type `v3.0.0-preview.1` and choose **Create new tag**. Target: **`v3`**, not `main`.
   - Tick **Set as a pre-release**, and leave **Set as the latest release** off, so that 2.5
     stays the latest release.
   - Publish. The tag starts the workflow **Platform release**, which checks the signatures,
     builds and tests the image, and publishes `ghcr.io/ibracorp/ibramenu:3.0.0-preview.1` and
     `:preview`. Watch it under **Actions**.
4. **The first time only,** make the image public: on the organisation's **Packages** page open
   `ibramenu`, **Package settings**, **Change visibility**, **Public**.
5. **Try it** on a machine that has never built IBRAMENU, with the steps in
   [the preview notes](../PREVIEW.md). The foot of every page must show the new version.

IBRAMENU 2.x is not touched by any of this. It reads the file `version` on `main`, and a tag or a
release does not change that.

## When something goes wrong

- **"The program is not the one that was signed"** in the release build: the code of the agent
  changed between signing and the tag. Nothing was published. Delete the tag and the release,
  remove `release/signatures/VERSION` in a pull request, and sign again on the newest `v3`.
- **A version that was published is never replaced.** Fix the problem and publish the next number.
- **The key may have leaked** (pasted somewhere, a stolen laptop with the note open): make a new
  key, add its public half as a second line in `release/public-key`, and publish a release signed
  with the **old** key. Agents that take it then trust both. From the release after that, sign
  with the new key, and one release later remove the old line. Tell users, because a leaked key
  stays good for agents that have not updated.
