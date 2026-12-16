//go:generate go run github.com/josephspurrier/goversioninfo/cmd/goversioninfo@v1.4.0 -platform-specific

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/danielpaulus/go-ios/ios"
	"github.com/danielpaulus/go-ios/ios/installationproxy"
	"github.com/redis/go-redis/v9"
	"github.com/zytjx/iDeviceInfoCmds/devicecolor"
	"github.com/zytjx/iDeviceInfoCmds/syscfgparser"
)

const deviceColorFileName = "iDeviceColor.json"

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

var keys = []string{
	"RegulatoryModelNumber",
	"TimeIntervalSince1970",
	"CarrierBundleInfo",
	//"CarrierBundleName",
	//"ActivationInfo", //not care the info. only for activation.
	"ActivationState",
	//"BasebandBootloaderVersion",
	"BasebandStatus",
	"BasebandVersion",
	"BasebandSerialNumber",
	"BluetoothAddress",
	"BuildVersion",
	"CPUArchitecture",
	"DeviceClass",
	"DeviceColor",
	"DeviceEnclosureColor",
	"DeviceCoverGlassColor",
	"DeviceHousingColor",
	"DeviceBackingColor",
	"DeviceName",
	"DieID",
	"FirmwareVersion",
	"HardwareModel",
	"HardwarePlatform",
	"HostAttached",
	//"IMLockdownEverRegisteredKey",
	"MobileEquipmentIdentifier",
	"InternationalMobileEquipmentIdentity",
	"MLBSerialNumber",
	"MobileSubscriberCountryCode",
	"MobileSubscriberNetworkCode",
	"ModelNumber",
	//"PartitionType",
	"PasswordProtected",
	"ProductType",
	"ProductVersion",
	"ProductionSOC",
	"ProtocolVersion",
	"RegionInfo",
	"SIMStatus",
	"SIMTrayStatus",
	"SerialNumber",
	//"SoftwareBehavior",
	//"SoftwareBundleVersion",
	"TelephonyCapability",
	"TimeIntervalSince1970",
	"TimeZone",
	"PhoneNumber",
	"PhoneNumber2",
	"TrustedHostAttached",
	"UniqueChipID",
	"UniqueDeviceID",
	"MobileEquipmentInfoCSN",
	"UseRaptorCerts",
	"Uses24HourClock",
	"WiFiAddress",
	"EthernetAddress",
	"IntegratedCircuitCardIdentity",
	"InternationalMobileSubscriberIdentity",
	"FirmwarePreflightInfo",
	"AirplaneMode",
	"MarketingName",
}

var batteryRegistryClasses = []string{"AppleSmartBattery", "IOPMPowerSource"}

// jailbreakAppPaths are known installed-app paths left behind by jailbreak tweaks/tools.
var jailbreakAppPaths = []string{
	"/Applications/Cydia.app",
	"/Applications/blackra1n.app",
	"/Applications/blacksn0w.app",
	"/Applications/greenpois0n.app",
	"/Applications/limera1n.app",
	"/Applications/redsn0w.app",
	"/Applications/FakeCarrier.app",
	"/Applications/Icy.app",
	"/Applications/IntelliScreen.app",
	"/Applications/MxTube.app",
	"/Applications/RockApp.app",
	"/Applications/SBSetttings.app",
	"/Applications/WinterBoard.app",
}

// jailbreakBundleIDs are known bundle identifiers of jailbreak loaders/tools.
var jailbreakBundleIDs = []string{
	"com.electrateam.chimera",
	"com.jakeashacks.rootlessJB3",
}

var COMPILE_VERSION = "26.12.16.0"

func main() {
	log.Printf("iDeviceInfoCmds version %s", COMPILE_VERSION)
	configureLogging()

	var redisCfg redisConfig
	var udid string
	var printInfo bool
	var printBattery bool

	flag.StringVar(&redisCfg.Addr, "redis", "127.0.0.1:6379", "Redis address")
	flag.StringVar(&redisCfg.Password, "redis-password", "", "Redis password")
	flag.IntVar(&redisCfg.DB, "redis-db", 0, "Redis database number")
	flag.DurationVar(&redisCfg.Timeout, "timeout", 10*time.Second, "device and Redis operation timeout")
	flag.StringVar(&udid, "udid", "", "Apple device UUID/UDID to read; empty means all connected devices")
	flag.BoolVar(&printInfo, "pi", false, "print all {UDID}_info fields to console")
	flag.BoolVar(&printBattery, "pb", false, "print all {UDID}_battery fields to console")
	flag.Parse()

	// if udid == "" {
	// 	log.Fatal("-udid cannot be empty")
	// }
	// uuid = udid

	ctx, cancel := context.WithTimeout(context.Background(), redisCfg.Timeout)
	defer cancel()

	if err := run(ctx, redisCfg, udid, printInfo, printBattery); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, redisCfg redisConfig, udid string, printInfo bool, printBattery bool) error {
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
	if udid == "" {
		udid = device.Properties.SerialNumber
	}
	client.HSet(ctx, "info_"+udid, "info_status", "updating")
	client.HSet(ctx, "battery_"+udid, "info_status", "updating")

	// for _, device := range devices {
	batteryErrCh := make(chan error, 1)
	go func(device ios.DeviceEntry) {
		batteryErrCh <- writeDeviceBatteryInfo(ctx, client, device, printBattery)
	}(device)

	key, fields, err := collectDeviceInfo(device)
	if err != nil {
		<-batteryErrCh
		client.HSet(ctx, "info_"+udid, "info_status", "failed")
		return err
	}

	if err := client.HSet(ctx, key, fields).Err(); err != nil {
		<-batteryErrCh
		client.HSet(ctx, "info_"+udid, "info_status", "failed")
		return fmt.Errorf("write redis key %s: %w", key, err)
	}

	_, sysCfgFields, err := collectDeviceSysCfg(device)
	if err != nil {
		<-batteryErrCh
		client.HSet(ctx, "info_"+udid, "info_status", "failed")
		return err
	}
	if err := client.HSet(ctx, key, sysCfgFields).Err(); err != nil {
		<-batteryErrCh
		return fmt.Errorf("write redis key %s: %w", key, err)
	}
	for name, value := range sysCfgFields {
		fields[name] = value
	}
	if printInfo {
		printRedisFields(fields)
	}

	if err := <-batteryErrCh; err != nil {
		client.HSet(ctx, "battery_"+udid, "info_status", "failed")
		return err
	}

	client.HSet(ctx, "info_"+udid, "info_status", "done")
	client.HSet(ctx, "battery_"+udid, "info_status", "done")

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

	jailbroken, err := detectJailbreak(device)
	if err != nil {
		return "", nil, fmt.Errorf("read device %s installed apps: %w", uuid, err)
	}
	fields["JailBreak"] = jailbroken

	if err := applyDeviceSpecColor(fields); err != nil {
		log.Printf("device %s spec color: %v", uuid, err)
	}

	fields["updated_at"] = time.Now().UTC().Format(time.RFC3339Nano)

	return redisInfoKey(uuid), fields, nil
}

// applyDeviceSpecColor sets DeviceSpecColor/DeviceSpecFrontColor/DeviceSpecBackColor
// fields from ProductType/DeviceColor/DeviceEnclosureColor, when a rule matches.
func applyDeviceSpecColor(fields map[string]any) error {
	productType, _ := fields["ProductType"].(string)
	deviceColor, _ := fields["DeviceColor"].(string)
	deviceEnclosureColor, _ := fields["DeviceEnclosureColor"].(string)
	if productType == "" || (deviceColor == "" && deviceEnclosureColor == "") {
		return nil
	}

	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	if err := devicecolor.Load(filepath.Join(filepath.Dir(exePath), deviceColorFileName)); err != nil {
		return err
	}

	rule, ok := devicecolor.Lookup(productType, deviceColor, deviceEnclosureColor)
	if !ok {
		return nil
	}
	fields["DeviceSpecColor"] = rule.DeviceSpecColor
	fields["DeviceSpecFrontColor"] = rule.DeviceSpecFrontColor
	fields["DeviceSpecBackColor"] = rule.DeviceSpecBackColor
	return nil
}

// detectJailbreak reports whether the device has any known jailbreak app installed,
// matched by app path or bundle identifier.
func detectJailbreak(device ios.DeviceEntry) (bool, error) {
	conn, err := installationproxy.New(device)
	if err != nil {
		return false, err
	}
	defer conn.Close()

	apps, err := conn.BrowseAllApps()
	if err != nil {
		return false, err
	}

	for _, app := range apps {
		if isJailbreakAppPath(app.Path()) || isJailbreakBundleID(app.CFBundleIdentifier()) {
			return true, nil
		}
	}
	return false, nil
}

func isJailbreakAppPath(path string) bool {
	if path == "" {
		return false
	}
	for _, jbPath := range jailbreakAppPaths {
		if path == jbPath || strings.HasSuffix(path, jbPath) {
			return true
		}
	}
	return false
}

func isJailbreakBundleID(bundleID string) bool {
	if bundleID == "" {
		return false
	}
	for _, jbID := range jailbreakBundleIDs {
		if bundleID == jbID {
			return true
		}
	}
	return false
}

func collectDeviceSysCfg(device ios.DeviceEntry) (string, map[string]any, error) {
	lockDownConn, err := ios.ConnectLockdownWithSession(device)
	if err != nil {
		return "", nil, err
	}
	defer lockDownConn.Close()

	value, err := lockDownConn.GetValueForDomain("SysCfgData", "com.apple.mobile.internal")
	if err != nil {
		return "", nil, fmt.Errorf("SysCfgData.com.apple.mobile.internal: %w", err)
	}
	sysCfgData, err := sysCfgDataBytes(value)
	if err != nil {
		return "", nil, fmt.Errorf("decode device %s sys cfg data: %w", device.Properties.SerialNumber, err)
	}
	sysCfg, err := syscfgparser.Parse(sysCfgData)
	if err != nil {
		return "", nil, fmt.Errorf("parse device %s sys cfg: %w", device.Properties.SerialNumber, err)
	}
	fields := make(map[string]any, len(sysCfg)+1)
	for name, value := range sysCfg {
		fields[name] = value
	}
	fields["updated_at"] = time.Now().UTC().Format(time.RFC3339Nano)

	return redisSysCfgKey(device.Properties.SerialNumber), fields, nil
}

func sysCfgDataBytes(value any) ([]byte, error) {
	switch value := value.(type) {
	case []byte:
		return value, nil
	case string:
		data, err := base64.StdEncoding.DecodeString(strings.TrimSpace(value))
		if err == nil {
			return data, nil
		}
		return []byte(value), nil
	default:
		return nil, fmt.Errorf("unexpected SysCfgData type %T", value)
	}
}

func appendDomainKeyFields(device ios.DeviceEntry, fields map[string]any) error {
	lockDownConn, err := ios.ConnectLockdownWithSession(device)
	if err != nil {
		return err
	}
	defer lockDownConn.Close()

	for _, key := range keys {
		value, err := lockDownConn.GetValue(key)
		if err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}

		fieldValue, err := redisHashValue(value)
		if err != nil {
			return fmt.Errorf("field %s: %w", key, err)
		}
		fields[key] = fieldValue
	}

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

func writeDeviceBatteryInfo(ctx context.Context, client *redis.Client, device ios.DeviceEntry, printBattery bool) error {
	key, fields, err := collectDeviceBatteryInfo(device)
	if err != nil {
		return err
	}

	if err := client.HSet(ctx, key, fields).Err(); err != nil {
		return fmt.Errorf("write redis key %s: %w", key, err)
	}
	if printBattery {
		printRedisFields(fields)
	}

	log.Printf("wrote %s", key)
	return nil
}

func printRedisFields(fields map[string]any) {
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		fmt.Printf("%s=%s\n", name, printValue(fields[name]))
	}
}

func printValue(value any) string {
	if value == nil {
		return ""
	}
	return fmt.Sprint(value)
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
	batteryLife, err := calculateBatteryLife(fields)
	if err != nil {
		return "", nil, fmt.Errorf("calculate device %s battery life: %w", udid, err)
	}
	fields["BatteryLife"] = batteryLife
	fields["source"] = className
	fields["updated_at"] = time.Now().UTC().Format(time.RFC3339Nano)

	return redisBatteryKey(udid), fields, nil
}

func calculateBatteryLife(fields map[string]any) (int, error) {
	nominalChargeCapacity, err := batteryCapacity(fields, "NominalChargeCapacity")
	if err != nil {
		return 0, err
	}
	designCapacity, err := batteryCapacity(fields, "DesignCapacity")
	if err != nil {
		return 0, err
	}
	if designCapacity <= 0 {
		return 0, errors.New("DesignCapacity must be greater than zero")
	}

	return int(math.Round(nominalChargeCapacity / designCapacity * 100)), nil
}

func batteryCapacity(fields map[string]any, name string) (float64, error) {
	value, ok := fields[name]
	if !ok {
		return 0, fmt.Errorf("missing %s", name)
	}

	capacity, err := strconv.ParseFloat(fmt.Sprint(value), 64)
	if err != nil || math.IsNaN(capacity) || math.IsInf(capacity, 0) {
		return 0, fmt.Errorf("invalid %s value %v", name, value)
	}
	return capacity, nil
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
	return "info_" + uuid
}

func redisBatteryKey(udid string) string {
	return "battery_" + udid
}

func redisSysCfgKey(udid string) string {
	return "syscfg_" + udid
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
