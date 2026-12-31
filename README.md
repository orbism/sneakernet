# sneakernet

**v0.1.0**

Copy files over ssh in a retro amber terminal. Your files on the left, the host's on the right.

![sneakernet copying dingdong.jpg to a host called toaster](docs/screenshot.png)

It uses the ssh you already have. Keys, agent, Keychain and `~/.ssh/config` work as they do now, and shell aliases such as `alias thebox="ssh -i ~/.ssh/key me@host"` show up as hosts.

When a copy takes more than a couple of seconds, the sneakers walk it over.

## Install

macOS or Linux, with [Go](https://go.dev/dl) 1.22 or newer:

```sh
git clone https://github.com/orbism/sneakernet
cd sneakernet
./install.sh
```

## Use

```sh
snet              # pick a host from the list
snet thebox       # connect to a host by name
snet me@host      # connect to any address
snet --setup      # choose files and hosts again
```

It opens with a short intro. Press enter to skip it after three seconds, or set `REDUCE_MOTION=1` to keep it still.

The first run asks which files in your home folder to read hosts from, then which hosts to list.

| Key | Does |
|---|---|
| `tab`, `h` | switch side, go to hosts |
| `enter`, `backspace` | open, go up |
| `space`, `a` | mark one, mark all |
| `p`, `g` | put to the host, get from it |
| `x` | stop copying |
| `n`, `r`, `d` | new folder, rename, delete |
| `/`, `.`, `R` | filter, show hidden files, refresh |
| `o` | type an address, and save it if you like |
| `:` | type a command: `put *.jpg`, `get logs`, `cd`, `lcd`, `mkdir`, `connect`, `quit`. `tab` completes commands, files, folders and hosts |
| `?`, `q` | help, quit |

## Your files

- Files are copied under a temporary name (`.snet-*.part`) and moved into place only when complete. A stopped or broken copy leaves the original alone.
- If a file already exists, it asks: skip, keep both, or replace. Setup can make it always skip or always keep both, never always replace.
- Deleting asks first and cannot be undone, on either side.
- Your shell files, ssh config and keys are never changed. Passwords are typed into ssh itself and never stored.
- If the connection drops mid-copy, a `.snet-*.part` file can stay on the host. It is safe to delete.
- Replacing a file keeps its permissions, but the new file belongs to the account you logged in with.

Settings are in `~/.config/sneakernet/config.json`.

## Limits

- Aliases that use variables other than `$HOME`, or run other commands, are skipped. Type those addresses with `o`.
- Links to folders inside a copied folder are skipped and listed.
- Needs a window of 72 by 20 or more. Colours look best in a terminal with full colour. With 16 colours or fewer, the sneakers stay home.

## Coming

- v0.1.1: colour follows the time of day, or stays amber or phosphor green
- v0.1.2: bulletin board interface
- v0.1.3: Midnight Commander style interface
- Later: Homebrew, a macOS installer, Windows

## Uninstall

```sh
./install.sh uninstall
```

## Test

```sh
go test ./...
```
