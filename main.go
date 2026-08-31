package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"time"

	"github.com/danielpaulus/go-ios/ios"
	"github.com/redis/go-redis/v9"
)

type redisConfig struct {
	Addr     string
	Password string
	DB       int
	Timeout  time.Duration
}

type deviceInfoPayload struct {
	UUID      string          `json:"uuid"`
	Device    ios.DeviceEntry `json:"device"`
	Info      map[string]any  `json:"info"`
	UpdatedAt time.Time       `json:"updated_at"`
}

func main() {
	var redisCfg redisConfig
	var uuid string
	var udid string

	flag.StringVar(&redisCfg.Addr, "redis", "127.0.0.1:6379", "Redis address")
	flag.StringVar(&redisCfg.Password, "redis-password", "", "Redis password")
	flag.IntVar(&redisCfg.DB, "redis-db", 0, "Redis database number")
	flag.DurationVar(&redisCfg.Timeout, "timeout", 10*time.Second, "device and Redis operation timeout")
	flag.StringVar(&uuid, "uuid", "", "Apple device UUID/UDID to read; empty means all connected devices")
	flag.StringVar(&udid, "udid", "", "alias for -uuid")
	flag.Parse()

	if uuid != "" && udid != "" && uuid != udid {
		log.Fatal("-uuid and -udid cannot be different")
	}
	if uuid == "" {
		uuid = udid
	}

	ctx, cancel := context.WithTimeout(context.Background(), redisCfg.Timeout)
	defer cancel()

	if err := run(ctx, redisCfg, uuid); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, redisCfg redisConfig, uuid string) error {
	devices, err := devicesToRead(uuid)
	if err != nil {
		return err
	}

	client := redis.NewClient(&redis.Options{
		Addr:     redisCfg.Addr,
		Password: redisCfg.Password,
		DB:       redisCfg.DB,
	})
	defer client.Close()

	if err := client.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("connect redis %s: %w", redisCfg.Addr, err)
	}

	for _, device := range devices {
		key, data, err := collectDeviceInfo(device)
		if err != nil {
			return err
		}

		if err := client.Set(ctx, key, data, 0).Err(); err != nil {
			return fmt.Errorf("write redis key %s: %w", key, err)
		}

		log.Printf("wrote %s", key)
	}

	return nil
}

func devicesToRead(uuid string) ([]ios.DeviceEntry, error) {
	if uuid != "" {
		device, err := ios.GetDevice(uuid)
		if err != nil {
			return nil, err
		}
		return []ios.DeviceEntry{device}, nil
	}

	deviceList, err := ios.ListDevices()
	if err != nil {
		return nil, err
	}
	if len(deviceList.DeviceList) == 0 {
		return nil, errors.New("no iOS devices are attached to this host")
	}
	return deviceList.DeviceList, nil
}

func collectDeviceInfo(device ios.DeviceEntry) (string, []byte, error) {
	uuid := device.Properties.SerialNumber
	if uuid == "" {
		return "", nil, errors.New("device serial number is empty")
	}

	info, err := ios.GetValuesPlist(device)
	if err != nil {
		return "", nil, fmt.Errorf("read device %s info: %w", uuid, err)
	}

	payload := deviceInfoPayload{
		UUID:      uuid,
		Device:    device,
		Info:      info,
		UpdatedAt: time.Now().UTC(),
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return "", nil, fmt.Errorf("marshal device %s info: %w", uuid, err)
	}

	return redisInfoKey(uuid), data, nil
}

func redisInfoKey(uuid string) string {
	return uuid + "_info"
}
