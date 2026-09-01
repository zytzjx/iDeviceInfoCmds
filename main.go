package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/danielpaulus/go-ios/ios"
	"github.com/redis/go-redis/v9"
)

type redisConfig struct {
	Addr     string
	Password string
	DB       int
	Timeout  time.Duration
}

const (
	diagnosticsRelayService = "com.apple.mobile.diagnostics_relay"
	diskUsageDomain         = "com.apple.disk_usage"
	iTunesDomain            = "com.apple.mobile.iTunes"
	wirelessLockdownDomain  = "com.apple.mobile.wireless_lockdown"
	batteryDomain           = "com.apple.mobile.battery"
	iTunesStoredDomain      = "com.apple.itunesstored"
	fmipDomain              = "com.apple.fmip"
	accessibilityDomain     = "com.apple.Accessibility"
)

type domainKey struct {
	domain string
	key    string
}

var domainKeys = []domainKey{
	{diskUsageDomain, "TotalDiskCapacity"},
	{diskUsageDomain, "TotalDataCapacity"},
	{diskUsageDomain, "TotalSystemCapacity"},
	{iTunesDomain, "iTunesSetupComplete"},
	{iTunesDomain, "SupportsAirTraffic"},
	{wirelessLockdownDomain, "SupportsWifiSyncing"},
	{batteryDomain, "BatteryCurrentCapacity"},
	{iTunesStoredDomain, "AppleID"},
	{fmipDomain, "IsAssociated"},
	{accessibilityDomain, "AssistiveTouchEnabledByiTunes"},
}

var batteryRegistryClasses = []string{"AppleSmartBattery", "IOPMPowerSource"}

func main() {
	var redisCfg redisConfig
	var udid string

	flag.StringVar(&redisCfg.Addr, "redis", "127.0.0.1:6379", "Redis address")
	flag.StringVar(&redisCfg.Password, "redis-password", "", "Redis password")
	flag.IntVar(&redisCfg.DB, "redis-db", 0, "Redis database number")
	flag.DurationVar(&redisCfg.Timeout, "timeout", 10*time.Second, "device and Redis operation timeout")
	flag.StringVar(&udid, "udid", "", "Apple device UUID/UDID to read; empty means all connected devices")
	flag.Parse()

	// if udid == "" {
	// 	log.Fatal("-udid cannot be empty")
	// }
	// uuid = udid

	ctx, cancel := context.WithTimeout(context.Background(), redisCfg.Timeout)
	defer cancel()

	if err := run(ctx, redisCfg, udid); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, redisCfg redisConfig, udid string) error {
	devices, err := devicesToRead(udid)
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

	device := devices[0]
	// for _, device := range devices {
	batteryErrCh := make(chan error, 1)
	go func(device ios.DeviceEntry) {
		batteryErrCh <- writeDeviceBatteryInfo(ctx, client, device)
	}(device)

	key, fields, err := collectDeviceInfo(device)
	if err != nil {
		<-batteryErrCh
		return err
	}

	if err := client.HSet(ctx, key, fields).Err(); err != nil {
		<-batteryErrCh
		return fmt.Errorf("write redis key %s: %w", key, err)
	}
	if err := <-batteryErrCh; err != nil {
		return err
	}

	log.Printf("wrote %s", key)
	// }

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

func collectDeviceInfo(device ios.DeviceEntry) (string, map[string]any, error) {
	uuid := device.Properties.SerialNumber
	if uuid == "" {
		return "", nil, errors.New("device serial number is empty")
	}

	info, err := ios.GetValuesPlist(device)
	if err != nil {
		return "", nil, fmt.Errorf("read device %s info: %w", uuid, err)
	}

	fields, err := redisHashFields(info)
	if err != nil {
		return "", nil, fmt.Errorf("marshal device %s info fields: %w", uuid, err)
	}
	if err := appendDomainKeyFields(device, fields); err != nil {
		return "", nil, fmt.Errorf("read device %s domain values: %w", uuid, err)
	}
	fields["updated_at"] = time.Now().UTC().Format(time.RFC3339Nano)

	return redisInfoKey(uuid), fields, nil
}

func appendDomainKeyFields(device ios.DeviceEntry, fields map[string]any) error {
	lockDownConn, err := ios.ConnectLockdownWithSession(device)
	if err != nil {
		return err
	}
	defer lockDownConn.Close()

	for _, domainKey := range domainKeys {
		value, err := lockDownConn.GetValueForDomain(domainKey.key, domainKey.domain)
		if err != nil {
			return fmt.Errorf("%s.%s: %w", domainKey.domain, domainKey.key, err)
		}

		fieldValue, err := redisHashValue(value)
		if err != nil {
			return fmt.Errorf("field %s: %w", domainKey.key, err)
		}
		fields[domainKey.key] = fieldValue
	}
	return nil
}

func writeDeviceBatteryInfo(ctx context.Context, client *redis.Client, device ios.DeviceEntry) error {
	key, fields, err := collectDeviceBatteryInfo(device)
	if err != nil {
		return err
	}

	if err := client.HSet(ctx, key, fields).Err(); err != nil {
		return fmt.Errorf("write redis key %s: %w", key, err)
	}

	log.Printf("wrote %s", key)
	return nil
}

func collectDeviceBatteryInfo(device ios.DeviceEntry) (string, map[string]any, error) {
	udid := device.Properties.SerialNumber
	if udid == "" {
		return "", nil, errors.New("device serial number is empty")
	}

	battery, className, err := readBatteryRegistry(device)
	if err != nil {
		return "", nil, fmt.Errorf("read device %s battery: %w", udid, err)
	}

	fields, err := redisHashFields(battery)
	if err != nil {
		return "", nil, fmt.Errorf("marshal device %s battery fields: %w", udid, err)
	}
	fields["source"] = className
	fields["updated_at"] = time.Now().UTC().Format(time.RFC3339Nano)

	return redisBatteryKey(udid), fields, nil
}

func readBatteryRegistry(device ios.DeviceEntry) (map[string]any, string, error) {
	var readErrs []error
	for _, className := range batteryRegistryClasses {
		registry, err := readIORegistryClass(device, className)
		if err == nil {
			return registry, className, nil
		}
		readErrs = append(readErrs, fmt.Errorf("%s: %w", className, err))
	}
	return nil, "", errors.Join(readErrs...)
}

func readIORegistryClass(device ios.DeviceEntry, className string) (map[string]any, error) {
	deviceConn, err := ios.ConnectToService(device, diagnosticsRelayService)
	if err != nil {
		return nil, err
	}
	defer deviceConn.Close()

	codec := ios.NewPlistCodec()
	request, err := codec.Encode(map[string]string{
		"Request":    "IORegistry",
		"EntryClass": className,
	})
	if err != nil {
		return nil, err
	}
	if err := deviceConn.Send(request); err != nil {
		return nil, err
	}

	response, err := codec.Decode(deviceConn.Reader())
	if err != nil {
		return nil, err
	}
	plist, err := ios.ParsePlist(response)
	if err != nil {
		return nil, err
	}

	status, _ := plist["Status"].(string)
	if status != "" && status != "Success" {
		return nil, fmt.Errorf("status %s", status)
	}
	diagnostics, ok := plist["Diagnostics"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("missing Diagnostics in response")
	}
	registry, ok := diagnostics["IORegistry"].(map[string]any)
	if !ok || len(registry) == 0 {
		return nil, fmt.Errorf("missing IORegistry in response")
	}
	return registry, nil
}

func redisInfoKey(uuid string) string {
	return uuid + "_info"
}

func redisBatteryKey(udid string) string {
	return udid + "_battery"
}

func redisHashFields(info map[string]any) (map[string]any, error) {
	fields := make(map[string]any, len(info))
	if err := appendRedisHashFields(fields, "", info); err != nil {
		return nil, err
	}
	return fields, nil
}

func appendRedisHashFields(fields map[string]any, prefix string, values map[string]any) error {
	for name, value := range values {
		fieldName := redisHashFieldName(prefix, name)
		dictionary, ok := value.(map[string]any)
		if ok {
			if err := appendRedisHashFields(fields, fieldName, dictionary); err != nil {
				return err
			}
			continue
		}

		fieldValue, err := redisHashValue(value)
		if err != nil {
			return fmt.Errorf("field %s: %w", fieldName, err)
		}
		fields[fieldName] = fieldValue
	}
	return nil
}

func redisHashFieldName(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "." + name
}

func redisHashValue(value any) (any, error) {
	switch value := value.(type) {
	case nil, bool,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		float32, float64:
		return value, nil
	case []byte:
		if text, ok := visibleText(value); ok {
			return text, nil
		}
		return base64.StdEncoding.EncodeToString(value), nil
	case string:
		if text, ok := decodedVisibleBase64(value); ok {
			return text, nil
		}
		return value, nil
	default:
		data, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		return string(data), nil
	}
}

func decodedVisibleBase64(value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", false
	}

	data, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		data, err = base64.RawStdEncoding.DecodeString(trimmed)
	}
	if err != nil {
		return "", false
	}
	return visibleText(data)
}

func visibleText(data []byte) (string, bool) {
	if len(data) == 0 || !utf8.Valid(data) {
		return "", false
	}
	text := string(data)
	for _, char := range text {
		if !unicode.IsPrint(char) || char == utf8.RuneError {
			return "", false
		}
	}
	return text, true
}
