# UniClipboard WeType plugin

`unic.wxime` connects UniClipboard to a WeType clipboard group through the
[WeType Go SDK](https://github.com/mkdir700/wx-ime-sdk). Install it explicitly.
Each backend instance uses its own WeType device identity and private state.
A new WeType device uses `Unic-<hostname>` as its name. Existing identities
keep their saved names.
The UniClipboard backend sync policy controls text and image sync in both
directions. The provider receipt means the service accepted the content.

## Install and pair (0.2.0)

Use UniClipboard Service and Desktop 2.9.0-build.6 or later. Build 5 lacks
the interactive management and channel confirmation protocol. Until a
compatible release is available, use builds from UniClipboard commit
`ba244887cfbf` or later, or stay on plugin 0.1.7.

```sh
unic plugin install https://github.com/mkdir700/unic-plugin-wxime --ref v0.2.0
unic plugin enable unic.wxime
```

Restart the service and open its settings. Choose
**查看本机配对码** to issue a code. Enter it in WeType, check the requesting
device, then approve it. Or choose **输入配对码**, enter the six digits
from WeType and approve there. Confirm clipboard sync in unic separately.
Once connected, choose **查看本机配对码** again to invite another device.
Check the requesting device before approving it. The existing local channel
and its sync settings are retained.
Cancellation cannot undo a completed provider change. Use **连接选项 →
恢复已有连接** if the provider joined but local registration did not finish.

Build from source with Go 1.27.4 or later, CGO, a C compiler, pkg-config
and OpenSSL development files with secp128r1 support. Windows subprocess
tests require static linking, as for release binaries.

## Legacy CLI pairing (0.1.7)

Use an initialized UniClipboard v2 profile. Version 0.1.7 requires a host
that supports package-relative PNG plugin icons and the
`image_files_as_images` manifest field. Use `--ref v0.1.5` with a host
that supports image files but does not support PNG plugin icons.

Install the prebuilt plugin for macOS (13+), Linux, or Windows (`amd64` / `arm64`).
The prebuilt binaries statically link OpenSSL `libcrypto`. The installer verifies
the SHA-256 digest.

```sh
unic plugin install https://github.com/mkdir700/unic-plugin-wxime --ref v0.1.7
unic plugin enable unic.wxime
```

To build from source (`--build`), use Go 1.27.3 or later on `PATH`, CGO, a C
compiler, `pkg-config`, and OpenSSL development files with secp128r1 support.
On macOS, install `openssl@3` and `pkg-config` with Homebrew and export
`PKG_CONFIG_PATH="$(brew --prefix openssl@3)/lib/pkgconfig"`. On Debian or
Ubuntu, install `build-essential`, `pkg-config`, and `libssl-dev`.

Restart the service after enabling the plugin. In WeType, generate a pairing
code for an authorized group. Run the following command. Enter the code at the
prompt and confirm the pairing in WeType when prompted.

```sh
unic channel pair unic.wxime
unic status
```

Pairing enables clipboard sync with the WeType group. Keep `unicd` running,
either directly or through Desktop, to receive updates. Exercise the pairing
only on accounts and devices you are authorized to use.

The plugin supports the latest clipboard value from WeType. It receives UTF-8
text and, when enabled, PNG, JPEG, HEIC/HEIF, WebP, and GIF images, converting
non-PNG images to PNG with orientation normalized and oversized images
downsampled to fit the 16 MiB / 16M-pixel limit (using ImageIO on macOS and
pure-Go decoders on Linux and Windows). It sends UTF-8 text up to 1 MiB and PNG
images up to 16 MiB, subject to the Engine and provider limits.
When the host can read a PNG representation of a single copied image file,
the plugin sends that representation as an image. General file transfer is
outside the external-channel profile. Metadata-only failure diagnostics (such
as provider rejection codes or rejected image formats, without clipboard
content) are written to a bounded `diagnostics.log` in the plugin's private
working directory.

Use **Sync images** under the backend's **Sync policy** in UniClipboard.
Policy changes apply while the service is running. The policy also applies to
existing installations that previously saved a separate plugin image setting.

After upgrading from a version with the separate plugin setting, run
`unic channel pair unic.wxime --resume` once to restore the local authorization
for the existing WeType group. The same command recovers a pairing that
completed at the provider before the local channel was saved.

Use the existing external-channel controls to pause the channel or disable
clipboard auto-apply. Removing the local channel removes its UniClipboard
authorization. To remove the WeType device from the group, use WeType.
Use a new UniClipboard backend instance to pair with a different group.

## Verify

```sh
mkdir -p artifacts
WXIME_E2E_RECEIPT="$PWD/artifacts/process.json" go test -race ./... -count=1
go build -mod=readonly ./cmd/unic-plugin-wxime
```

The process test drives the public Engine API and the real streamed plugin RPC
through a child process with a local provider fixture. It also verifies device
names and identity reuse through the real SDK's offline startup path. The pinned
SDK has a separate end-to-end suite for its WeType HTTP and file transports.
