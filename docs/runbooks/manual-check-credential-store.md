# Manual check: profile credentials live in the OS credential store (TC-025)

TESTING.md TC-025 says a profile's credential is kept in the OS credential store and never in the profile file or in logs. Unit tests use a fake store, so a person runs this check once on each OS (Windows, macOS, Linux) before each release that changes `starpath profile` or the `remote` package. It takes about 30 minutes on a new computer, mostly spent on downloads and image builds, and about 5 minutes after that.

You need no knowledge of Starpath. Each step says what to run and what you should see. Write the results in the [record](#record-the-result) at the end.

**Background.** Starpath is a self-hosted service. Its `starpath` command line (the CLI) manages a *deployment*, a folder plus the Docker containers it runs. A *gateway* answers API calls on port 19480. A *profile* tells the CLI how to reach a gateway from anywhere on the machine: the profile's name and URL go in a small config file, and its secret credential (`sp_…`) goes in the OS's own password store:

| OS | Credential store | Entry |
|---|---|---|
| Windows | Credential Manager, under Windows Credentials | `starpath:<profile>` |
| macOS | the login Keychain | generic password, service `starpath`, account `<profile>` |
| Linux | the Secret Service (GNOME Keyring or KWallet) | attributes `service=starpath`, `username=<profile>` |

In this check, your own local deployment is the "remote" gateway the profile points to.

## 1. Install the tools

| Tool | Windows (PowerShell) | macOS | Linux (Debian/Ubuntu) |
|---|---|---|---|
| Git | `winget install Git.Git` | `xcode-select --install` | `sudo apt install git` |
| Docker with Compose v2 | `winget install Docker.DockerDesktop`, then start Docker Desktop | install Docker Desktop and start it | install Docker Engine and the compose plugin ([docs.docker.com](https://docs.docker.com/engine/install/)) |
| Go 1.27.5 or later | `winget install GoLang.Go` | `brew install go` | from [go.dev/dl](https://go.dev/dl/) |
| Linux only: a Secret Service and `secret-tool` | — | — | `sudo apt install gnome-keyring libsecret-tools`. A desktop session normally runs the keyring already. |

Open a **new** terminal so the new tools are on your `PATH`, then check them:

```sh
git --version
docker version          # shows both a Client and a Server section
docker compose version  # v2.x
go version
```

If `docker version` has no Server section, Docker isn't running: start Docker Desktop (or `sudo systemctl start docker`) and try again.

## 2. Get the code and build it

```sh
git clone https://github.com/Bankole2000/starpath.git
cd starpath
cd apps/cli
go build -o ../../bin/ ./cmd/starpath
cd ../..
docker build -f apps/pipeline/Dockerfile -t ghcr.io/bankole2000/starpath-pipeline:dev .
docker build -f apps/gateway/Dockerfile  -t ghcr.io/bankole2000/starpath-gateway:dev .
docker build -f apps/mcp/Dockerfile      -t ghcr.io/bankole2000/starpath-mcp:dev .
```

The first build downloads Go modules and base images, which takes a few minutes. Then make `starpath` runnable from any folder. Use the full path to your clone:

- Windows (PowerShell): `Set-Alias starpath "$PWD\bin\starpath.exe"`
- macOS and Linux: `alias starpath="$PWD/bin/starpath"`

The alias lasts until you close the terminal. Use the same terminal for every step below. `starpath version` should print version `dev`.

## 3. Start a deployment (the test gateway)

```sh
starpath init --dir ~/starpath-local --name local
cd ~/starpath-local
starpath doctor     # every check is "ok"
starpath up         # the first run builds the database image: a few minutes
```

On Windows PowerShell, `~/starpath-local` works as written.

`up` ends with a status table in which postgres, redis, gateway and mcp are healthy. Check that the gateway answers:

```sh
curl http://127.0.0.1:19480/healthz
```

On Windows PowerShell, type `curl.exe`, not `curl`. You should see `{"status":"ok"}`. `/v1/health` would answer 401, because it needs a credential. If not, see [troubleshooting.md](troubleshooting.md).

`init` wrote the deployment's operator credential to `secrets/operator_token` in this folder. It is the credential you will store in the profile. **Don't print it or paste it into chats, tickets or this record.**

## 4. Leave the deployment folder

Inside a deployment folder, commands use that deployment directly and ignore profiles. Go somewhere else so the profile is really used:

```sh
cd ~
```

## 5. Add the profile

```sh
starpath profile add staging --url http://127.0.0.1:19480
```

It asks `Credential for staging (sp_…):` and doesn't show what you type.

1. Open `~/starpath-local/secrets/operator_token` in a text editor, copy the one line in it, paste it at the prompt and press Enter. Close the editor without saving.
2. **Expected:**
   - no warning. The CLI warns about plain http only for addresses other than `127.0.0.1` and `localhost`.
   - "Added" with the profile name, the URL, and who the credential belongs to (the operator).

**Also check:** a wrong credential is refused, and nothing is stored. Run `starpath profile add bad --url http://127.0.0.1:19480` and type `sp_nope`. It should say "That is not a Starpath credential." Then `starpath profile list` shows no `bad` profile.

## 6. Use the profile

```sh
starpath profile use staging
starpath profile list       # staging is marked current; no credential is shown
starpath apps list          # runs through the gateway, with no --profile flag
starpath apps list --profile staging --verbose
```

**Expected:** `apps list` succeeds both times. Its list may be empty, which is fine. With `--verbose` the extra lines name the gateway URL and the profile, never the credential.

## 7. Find the credential in the OS store

**Windows.**

```powershell
cmdkey /list:starpath:staging
```

It lists one entry: `Target: starpath:staging`, `Type: Generic`, `User: staging`. You can also open Control Panel, then Credential Manager, then Windows Credentials, and find `starpath:staging`.

**macOS.**

```sh
security find-generic-password -s starpath -a staging
```

It prints the entry's attributes (`"svce"<blob>="starpath"`, `"acct"<blob>="staging"`) without the password. Don't add `-w`: that would print the credential.

**Linux.**

```sh
secret-tool search service starpath username staging
```

It lists one item, with `attribute.service = starpath` and `attribute.username = staging`. It also shows `secret = …`: don't copy that line anywhere.

**Expected:** exactly one entry for `staging`. There is none for `bad`.

## 8. Check the credential isn't in the profile file

The profile file is in your user configuration folder:

| OS | File |
|---|---|
| Windows | `%AppData%\starpath\config.yaml`, e.g. `C:\Users\<you>\AppData\Roaming\starpath\config.yaml` |
| macOS | `~/Library/Application Support/starpath/config.yaml` |
| Linux | `~/.config/starpath/config.yaml` |

Open it. **Expected:** only `current: staging` and a `profiles:` entry with a `url:`. Then search it for the credential prefix:

- Windows: `Select-String -Path "$env:AppData\starpath\config.yaml" -Pattern "sp_"`
- macOS: `grep -c sp_ ~/Library/Application\ Support/starpath/config.yaml`
- Linux: `grep -c sp_ ~/.config/starpath/config.yaml`

**Expected:** no match: nothing on Windows, `0` on macOS and Linux.

## 9. Check the credential isn't in the logs

These commands use the token file as the search pattern, so the credential is never typed or shown.

First, save the CLI's own output:

```sh
starpath apps list --profile staging --verbose > cli-out.txt 2>&1
```

Then search it, and the gateway's logs, for the credential:

**macOS and Linux.**

```sh
grep -c -F -f ~/starpath-local/secrets/operator_token cli-out.txt
cd ~/starpath-local && starpath logs gateway > ~/gateway-log.txt 2>&1; cd ~
grep -c -F -f ~/starpath-local/secrets/operator_token ~/gateway-log.txt
```

**Windows (PowerShell).**

```powershell
$t = (Get-Content ~/starpath-local/secrets/operator_token -Raw).Trim()
(Select-String -Path cli-out.txt -SimpleMatch $t).Count
cd ~/starpath-local; starpath logs gateway *> ~/gateway-log.txt; cd ~
(Select-String -Path ~/gateway-log.txt -SimpleMatch $t).Count
Remove-Variable t
```

**Expected:** `0` for both files. `gateway-log.txt` does have lines for the requests you made, which shows you searched the right log.

Check your shell history too: the credential was never on a command line. Search the history for `sp_op_`, or look at the last few commands with `history` or, on Windows, `Get-History`. **Expected:** no match.

Delete `cli-out.txt` and `gateway-log.txt` afterwards.

## 10. Remove the profile

```sh
starpath profile remove staging
starpath apps list --profile staging
```

**Expected:** `remove` reports the profile removed, and the second command fails because the profile is unknown. Repeat step 7: the `starpath:staging` entry is gone. The profile file no longer lists `staging`.

## 11. Clean up

```sh
cd ~/starpath-local
starpath down
```

Keep `~/starpath-local` for the next check, or delete the folder when you're done with it.

## Record the result

Add a comment to the release's test issue (or to the PR that changed profiles), without any credential:

```
TC-025 manual check — <OS and version>, starpath <commit or version>, <date>, <name>
- [ ] 5. profile add stored the profile; a malformed credential was refused and nothing stored
- [ ] 6. profile use / apps list reached the gateway without --profile; --verbose showed no credential
- [ ] 7. exactly one store entry (starpath / staging)
- [ ] 8. the profile file has the URL and no "sp_"
- [ ] 9. CLI output, gateway log and shell history have no credential
- [ ] 10. profile remove deleted the store entry and the file entry
Notes: <anything unexpected, with the exact message>
```

If a step fails, write down the command, its full output (with any credential removed) and `starpath version`.
