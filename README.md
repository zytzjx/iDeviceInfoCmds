# iDeviceInfoCmds

Read connected Apple device information with [`github.com/danielpaulus/go-ios`](https://github.com/danielpaulus/go-ios) and write the Info values to Redis with `HSET`.

Each device is stored as a Redis hash at:

```text
{UUID}_info
```

Battery registry values are read in a separate goroutine and stored as a Redis hash at:

```text
{UUID}_battery
```

Each Info key becomes one hash field. Dictionary values are flattened with dot-separated field names, and Data/Base64 values are decoded before writing when the decoded bytes are visible UTF-8 text. Other nested values are stored as JSON strings.

Battery data is read from the diagnostics relay with `AppleSmartBattery` first. If that fails, `IOPMPowerSource` is used as the fallback.

Additional values are read by domain/key and written to the same Redis hash using the key name as the hash field, including disk usage, iTunes, wireless lockdown, battery, Apple ID, Find My, and `AssistiveTouchEnabledByiTunes` values.

## Usage

```sh
go run . -redis 127.0.0.1:6379
```

## Windows build

Windows executables include version information from `versioninfo.json`. If the
version metadata changes, regenerate the Windows resource files before building:

```powershell
go generate ./...
go build -ldflags "-s -w -X main.COMPILE_VERSION=$(Get-Date -Format 'yy.MM.dd.HHmm')" -o iDeviceInfoCmds.exe .
```

To build a Windows executable from another platform, set the Windows target first:

```powershell
go generate ./...
$env:GOOS='windows'
$env:GOARCH='amd64'
go build -o iDeviceInfoCmds.exe .
$env:GOOS=$null
$env:GOARCH=$null
```

Read one device only:

```sh
go run . -udid YOUR_DEVICE_UDID -redis 127.0.0.1:6379
```

Redis options:

```sh
go run . \
  -redis 127.0.0.1:6379 \
  -redis-password '' \
  -redis-db 0 \
  -timeout 10s
```

Print Redis hash fields to console while writing:

```sh
go run . -udid YOUR_DEVICE_UDID -pi -pb
```

`-pi` prints all `{UUID}_info` fields and `-pb` prints all `{UUID}_battery` fields in `Key=value` format.

For iOS 17+ devices, go-ios may require a tunnel daemon first:

```sh
sudo ios tunnel start
```