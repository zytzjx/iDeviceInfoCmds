# iDeviceInfoCmds

Read connected Apple device information with [`github.com/danielpaulus/go-ios`](https://github.com/danielpaulus/go-ios) and write the result to Redis.

Each device is stored as JSON at:

```text
{UUID}_info
```

## Usage

```sh
go run . -redis 127.0.0.1:6379
```

Read one device only:

```sh
go run . -uuid YOUR_DEVICE_UDID -redis 127.0.0.1:6379
```

Redis options:

```sh
go run . \
  -redis 127.0.0.1:6379 \
  -redis-password '' \
  -redis-db 0 \
  -timeout 10s
```

For iOS 17+ devices, go-ios may require a tunnel daemon first:

```sh
sudo ios tunnel start
```