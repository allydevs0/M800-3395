package main

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"image"
	"math"
	"math/rand"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
	"github.com/gen2brain/malgo"
	"github.com/kbinani/screenshot"
)

type DPIStage struct {
	Value int    `json:"value"`
	Color string `json:"color"`
}

type ProfileData struct {
	Name      string     `json:"name"`
	DPIStages []DPIStage `json:"dpiStages"`
	ActiveDPI int        `json:"activeDpi"`
	LightMode int        `json:"lightMode"` // 0x10, 0x40, 0x70, 0xb0, etc.
	LightSpeed int       `json:"lightSpeed"` // 0x01-0x03
	Color     string     `json:"color"`
	Buttons   []int      `json:"buttons"` // Mapping for 6 buttons
}

// App struct
type App struct {
	ctx        context.Context
	mousePath  string
	syncMutex  sync.Mutex
	isSyncing  bool
	isScreenSyncing bool
	syncDevice *malgo.Device
	syncCtx    *malgo.AllocatedContext
	screenSyncCancel context.CancelFunc
	lastUpdate time.Time
	discoveryLogs []string
	logsMutex     sync.Mutex
	baseR         byte
	baseG         byte
	baseB         byte
}

// NewApp creates a new App application struct
func NewApp() *App {
	return &App{}
}

// startup is called when the app starts
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	a.mousePath = a.findPath()
	
	// Create profiles directory if it doesn't exist
	os.MkdirAll("profiles", 0755)

	// Tune the Go runtime for minimal memory overhead in low-target environments.
	debug.SetGCPercent(20) 
	
	if a.mousePath == "" {
		fmt.Println("Mouse M800 not spotted in discovery")
	} else {
		fmt.Println("HID Connection Established:", a.mousePath)
	}
}

// shutdown
func (a *App) shutdown(ctx context.Context) {
    if a.isSyncing {
        a.StopMusicSync()
    }
    if a.isScreenSyncing {
        a.StopScreenSync()
    }
    // Release system handles and return all allocated memory pages to the OS.
    debug.FreeOSMemory()
}

var (
	hidDll          = syscall.NewLazyDLL("hid.dll")
	hidD_SetFeature = hidDll.NewProc("HidD_SetFeature")
	hidD_GetAttributes = hidDll.NewProc("HidD_GetAttributes")
	hidD_GetProductString = hidDll.NewProc("HidD_GetProductString")
	hidD_GetHidGuid       = hidDll.NewProc("HidD_GetHidGuid")

	setupApiDll = syscall.NewLazyDLL("setupapi.dll")
	setupDiGetClassDevs          = setupApiDll.NewProc("SetupDiGetClassDevsW")
	setupDiEnumDeviceInterfaces  = setupApiDll.NewProc("SetupDiEnumDeviceInterfaces")
	setupDiGetDeviceInterfaceDetail = setupApiDll.NewProc("SetupDiGetDeviceInterfaceDetailW")
	setupDiDestroyDeviceInfoList = setupApiDll.NewProc("SetupDiDestroyDeviceInfoList")
)

type DeviceInterfaceData struct {
	Size             uint32
	InterfaceClassGuid syscall.GUID
	Flags            uint32
	Reserved         uintptr
}

type DeviceInterfaceDetailData struct {
	Size       uint32
	DevicePath [1]uint16
}

type HIDAttributes struct {
	Size      uint32
	VendorID  uint16
	ProductID uint16
	Version   uint16
}

type DeviceInfo struct {
	Path    string
	Product string
	VID     uint16
	PID     uint16
}

// queryHIDDevices iterates over HID devices dynamically using Windows SetupAPI
func (a *App) queryHIDDevices() ([]DeviceInfo, error) {
	var found []DeviceInfo
	
	a.addDiscoveryLog("=== DISCOVERY SESSION STARTED ===")
	
	var hidGuid syscall.GUID
	hidD_GetHidGuid.Call(uintptr(unsafe.Pointer(&hidGuid)))

	const DIGCF_PRESENT = 0x00000002
	const DIGCF_DEVICEINTERFACE = 0x00000010
	
	handle, _, _ := setupDiGetClassDevs.Call(
		uintptr(unsafe.Pointer(&hidGuid)), 0, 0, DIGCF_PRESENT|DIGCF_DEVICEINTERFACE,
	)
	if handle == uintptr(syscall.InvalidHandle) {
		return nil, fmt.Errorf("falha ao obter lista de dispositivos HID")
	}
	defer setupDiDestroyDeviceInfoList.Call(handle)

	var interfaceData DeviceInterfaceData
	interfaceData.Size = uint32(unsafe.Sizeof(interfaceData))

	for i := 0; ; i++ {
		ret, _, _ := setupDiEnumDeviceInterfaces.Call(
			handle, 0, uintptr(unsafe.Pointer(&hidGuid)), uintptr(i), uintptr(unsafe.Pointer(&interfaceData)),
		)
		if ret == 0 {
			break
		}

		var detailSize uint32
		setupDiGetDeviceInterfaceDetail.Call(handle, uintptr(unsafe.Pointer(&interfaceData)), 0, 0, uintptr(unsafe.Pointer(&detailSize)), 0)

		if detailSize == 0 {
			continue
		}

		// Detail data buffer
		buffer := make([]byte, detailSize)
		// On x64 Windows, SP_DEVICE_INTERFACE_DETAIL_DATA_W expects cbSize = 8
		if unsafe.Sizeof(uintptr(0)) == 8 {
			*(*uint32)(unsafe.Pointer(&buffer[0])) = 8
		} else {
			*(*uint32)(unsafe.Pointer(&buffer[0])) = 5
		}

		ret, _, _ = setupDiGetDeviceInterfaceDetail.Call(
			handle, uintptr(unsafe.Pointer(&interfaceData)), uintptr(unsafe.Pointer(&buffer[0])), uintptr(detailSize), 0, 0,
		)

		if ret != 0 {
			// Path starts at offset 4 in the buffer
			path := syscall.UTF16ToString((*[4096]uint16)(unsafe.Pointer(&buffer[4]))[:])
			
			// Filter and Log potential candidates
			pLower := strings.ToLower(path)
			
			// Inclusive filters for Delux/Beken VIDs and identified PIDs
			isTargetVID := strings.Contains(pLower, "vid_1d57") || strings.Contains(pLower, "vid_258a")
			isTargetInterface := strings.Contains(pLower, "&col04") || strings.Contains(pLower, "&col01")
			
			if isTargetVID && isTargetInterface {
				// 1. First probe with 0 access (no special permissions required) to verify identity
				devHandle, err := syscall.CreateFile(syscall.StringToUTF16Ptr(path), 0, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
				
				if err != nil {
					// Capture exact OS error (5=Access Denied, 32=Sharing Violation, 2=Not Found)
					errno, _ := err.(syscall.Errno)
					a.addDiscoveryLog(fmt.Sprintf("PROBE FAIL [%d]: %s", int(errno), path))
					continue
				}

				attr := HIDAttributes{Size: 12}
				hidD_GetAttributes.Call(uintptr(devHandle), uintptr(unsafe.Pointer(&attr)))
				
				buf := make([]uint16, 128)
				hidD_GetProductString.Call(uintptr(devHandle), uintptr(unsafe.Pointer(&buf[0])), 256)
				prod := syscall.UTF16ToString(buf)
				syscall.CloseHandle(devHandle)

				// 2. If it is our mouse, try the Full Hook (Read/Write)
				a.addDiscoveryLog(fmt.Sprintf("MATCH: VID_%04X PID_%04X - %s", attr.VendorID, attr.ProductID, prod))
				
				fullHandle, err := syscall.CreateFile(syscall.StringToUTF16Ptr(path), syscall.GENERIC_READ|syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
				if err == nil {
					found = append(found, DeviceInfo{
						Path:    path,
						Product: prod,
						VID:     attr.VendorID,
						PID:     attr.ProductID,
					})
					syscall.CloseHandle(fullHandle)
					a.addDiscoveryLog("HOOK SUCCESS: " + path)
				} else {
					errno, _ := err.(syscall.Errno)
					a.addDiscoveryLog(fmt.Sprintf("HOOK FAIL [%d]: %s", int(errno), path))
				}
			}
		}
	}

	// Sort found devices so Col04 comes first if multiple interfaces match
	// This ensures we hook the Lighting/Control port as primary.
	for i, d := range found {
		if strings.Contains(strings.ToLower(d.Path), "&col04") {
			// Swap to front
			found[0], found[i] = found[i], found[0]
			break
		}
	}

	return found, nil
}

func (a *App) addDiscoveryLog(msg string) {
	a.logsMutex.Lock()
	defer a.logsMutex.Unlock()
	a.discoveryLogs = append(a.discoveryLogs, msg)
	if len(a.discoveryLogs) > 100 {
		a.discoveryLogs = a.discoveryLogs[1:]
	}
}

// GetDiscoveryLogs returns the background discovery logs
func (a *App) GetDiscoveryLogs() []string {
	a.logsMutex.Lock()
	defer a.logsMutex.Unlock()
	return a.discoveryLogs
}

// GetRawDevicePaths returns every HID device path found (Diagnostic tool)
func (a *App) GetRawDevicePaths() ([]string, error) {
	var paths []string
	
	var hidGuid syscall.GUID
	hidD_GetHidGuid.Call(uintptr(unsafe.Pointer(&hidGuid)))
	
	const DIGCF_PRESENT = 0x00000002
	const DIGCF_DEVICEINTERFACE = 0x00000010
	
	handle, _, _ := setupDiGetClassDevs.Call(uintptr(unsafe.Pointer(&hidGuid)), 0, 0, DIGCF_PRESENT|DIGCF_DEVICEINTERFACE)
	if handle == uintptr(syscall.InvalidHandle) { return nil, fmt.Errorf("err") }
	defer setupDiDestroyDeviceInfoList.Call(handle)
	
	var interfaceData DeviceInterfaceData
	interfaceData.Size = uint32(unsafe.Sizeof(interfaceData))
	
	for i := 0; ; i++ {
		ret, _, _ := setupDiEnumDeviceInterfaces.Call(handle, 0, uintptr(unsafe.Pointer(&hidGuid)), uintptr(i), uintptr(unsafe.Pointer(&interfaceData)))
		if ret == 0 { break }
		
		var detailSize uint32
		setupDiGetDeviceInterfaceDetail.Call(handle, uintptr(unsafe.Pointer(&interfaceData)), 0, 0, uintptr(unsafe.Pointer(&detailSize)), 0)
		if detailSize == 0 { continue }
		
		buffer := make([]byte, detailSize)
		if unsafe.Sizeof(uintptr(0)) == 8 { *(*uint32)(unsafe.Pointer(&buffer[0])) = 8 } else { *(*uint32)(unsafe.Pointer(&buffer[0])) = 5 }
		
		ret, _, _ = setupDiGetDeviceInterfaceDetail.Call(handle, uintptr(unsafe.Pointer(&interfaceData)), uintptr(unsafe.Pointer(&buffer[0])), uintptr(detailSize), 0, 0)
		if ret != 0 {
			paths = append(paths, syscall.UTF16ToString((*[4096]uint16)(unsafe.Pointer(&buffer[4]))[:]))
		}
	}
	return paths, nil
}

// ExportDiagnostics saves the raw HID scan to a local file
func (a *App) ExportDiagnostics() (string, error) {
	paths, err := a.GetRawDevicePaths()
	if err != nil {
		return "", err
	}
	content := strings.Join(paths, "\n")
	err = os.WriteFile("diag_hid.txt", []byte(content), 0644)
	if err != nil {
		return "", err
	}
	return "Escrito em diag_hid.txt", nil
}


func (a *App) findPath() string {
	// 1. Try cached path first (Fast Hook)
	cached := a.loadDevicePath()
	if cached != "" {
		a.addDiscoveryLog("ATTEMPTING CACHED PATH: " + cached)
		devHandle, err := syscall.CreateFile(syscall.StringToUTF16Ptr(cached), syscall.GENERIC_READ|syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
		if err == nil {
			syscall.CloseHandle(devHandle)
			a.addDiscoveryLog("CACHE HIT: Connection Restored")
			return cached
		}
		a.addDiscoveryLog("CACHE MISS: Path invalid or device moved")
	}

	// 2. Fallback to Super-Scanner
	devs, _ := a.queryHIDDevices()
	if len(devs) > 0 {
		path := devs[0].Path
		a.saveDevicePath(path)
		return path
	}
	return ""
}

func (a *App) saveDevicePath(path string) {
	os.MkdirAll("profiles", 0755)
	os.WriteFile("profiles/device.cfg", []byte(path), 0644)
}

func (a *App) loadDevicePath() string {
	data, err := os.ReadFile("profiles/device.cfg")
	if err != nil {
		return ""
	}
	return string(data)
}

func makePayload(r, g, b byte) []byte {
	sum := uint16(r) + uint16(g) + uint16(b)
	byte11 := byte((sum + 255) >> 8)
	if byte11 == 0 {
		byte11 = 1
	}
	cs := byte(sum + 0xbc)
	return []byte{0x05, 0x0f, 0x01, 0x10, 0x01, 0xa8, r, g, b, 0x02, 0x01, byte11, cs}
}

func (a *App) SetColor(r, g, b int) error {
    a.syncMutex.Lock()
    if a.isSyncing {
        a.syncMutex.Unlock()
        a.StopMusicSync()
        a.syncMutex.Lock() // Re-lock after stopping
    }
    a.syncMutex.Unlock()
    return a.sendColor(byte(r), byte(g), byte(b))
}

func (a *App) sendColor(r, g, b byte) error {
	if a.mousePath == "" {
		a.mousePath = a.findPath()
		if a.mousePath == "" {
			return fmt.Errorf("mouse não encontrado")
		}
	}

	pathPtr, _ := syscall.UTF16PtrFromString(a.mousePath)
	handle, err := syscall.CreateFile(pathPtr, syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(handle)

	payload := makePayload(r, g, b)
	ret, _, _ := hidD_SetFeature.Call(uintptr(handle), uintptr(unsafe.Pointer(&payload[0])), uintptr(len(payload)))
	if ret == 0 {
		return fmt.Errorf("falha ao enviar comando HID")
	}

	a.lastUpdate = time.Now()
	return nil
}

func (a *App) SetEffect(mode, speed int, rIn, gIn, bIn int) error {
	a.syncMutex.Lock()
	defer a.syncMutex.Unlock()

	if a.mousePath == "" {
		a.mousePath = a.findPath()
		if a.mousePath == "" {
			return fmt.Errorf("mouse não encontrado")
		}
	}

	r, g, b := byte(rIn), byte(gIn), byte(bIn)
	lvl := byte(0xa8) // Static high level for effects
	m := byte(mode)
	s := byte(speed)

	// Standard Profile Sequence bytes observed in Wireshark (Reports 05 use these as sub-identifiers)
	byte10 := byte(0x02)
	byte11 := byte(0x01)
	
	// Adjust dynamic parameters based on the specific Mode discovered via logic tracing.
	if m == 0x40 || m == 0xb0 || m == 0x70 {
		byte11 = 0x02
		if m == 0x70 || m == 0xb0 {
			byte11 = 0x03
		}
		if m == 0x70 {
			byte10 = 0x03
			byte11 = 0x02
		}
	}

	// UNIVERSAL CHECKSUM FORMULA (Verified against 0x10, 0x40, 0x70, 0xb0)
	// cs = (R + G + B + Level + Mode + Speed + Byte10 + Byte11) % 256
	sum := int(r) + int(g) + int(b) + int(lvl) + int(m) + int(s) + int(byte10) + int(byte11)
	cs := byte(sum % 256)

	payload := []byte{0x05, 0x0f, 0x01, m, s, lvl, r, g, b, byte10, byte11, 0x02, cs}
	
	pathPtr, _ := syscall.UTF16PtrFromString(a.mousePath)
	handle, err := syscall.CreateFile(pathPtr, syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(handle)

	ret, _, _ := hidD_SetFeature.Call(uintptr(handle), uintptr(unsafe.Pointer(&payload[0])), uintptr(len(payload)))
	if ret == 0 {
		return fmt.Errorf("firmware reject on lighting effect write")
	}

	return nil
}

func (a *App) SetButtonMapping(mapping []int) error {
	a.syncMutex.Lock()
	defer a.syncMutex.Unlock()

	if a.mousePath == "" {
		a.mousePath = a.findPath()
		if a.mousePath == "" {
			return fmt.Errorf("mouse não encontrado")
		}
	}

	// Payload Report 08: Button Settings Table (59 bytes)
	// Structure discovered via Wireshark analysis of profile switching.
	payload := make([]byte, 59)
	payload[0] = 0x08
	payload[1] = 0x3b
	payload[2] = 0x01

	// In the M800, buttons are triplets (Value, 0x00, 0x00)
	// Hardware Button Map (Standard): 1:L(0x01), 2:R(0x02), 3:M(0x03), 4:F(0x04), 5:B(0x0d), 6:DPI(0x01?)
	// Note: Indices 3, 6, 9, 12, 15, 18 seem to be the primary mapping domain.
	for i, val := range mapping {
		if i >= 6 { break }
		idx := 3 + (i * 3)
		payload[idx] = byte(val)
	}

	// Tail padding and checksum (0x65 constant observed in static configs)
	payload[58] = 0x65 

	pathPtr, _ := syscall.UTF16PtrFromString(a.mousePath)
	handle, err := syscall.CreateFile(pathPtr, syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(handle)

	ret, _, _ := hidD_SetFeature.Call(uintptr(handle), uintptr(unsafe.Pointer(&payload[0])), uintptr(len(payload)))
	if ret == 0 {
		return fmt.Errorf("hardware reject on button mapping write")
	}

	return nil
}

func (a *App) sendBrightness(level int, r, g, b byte) error {
	if a.mousePath == "" {
		a.mousePath = a.findPath()
		if a.mousePath == "" {
			return fmt.Errorf("mouse não encontrado")
		}
	}

	pathPtr, _ := syscall.UTF16PtrFromString(a.mousePath)
	handle, err := syscall.CreateFile(pathPtr, syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(handle)

	lvl := byte(level)
	sum := uint16(r) + uint16(g) + uint16(b)
	byte11 := byte((sum + 255) >> 8)
	if byte11 == 0 { byte11 = 1 }
	
	// Implementation of the hardware checksum algorithm verified against Wireshark captures.
	// The checksum evaluation strictly adheres to: cs = R + G + B + byte4(3) + level + 19 = R+G+B+level+22
	cs := byte(int(r) + int(g) + int(b) + int(lvl) + 22)
	
	payload := []byte{0x05, 0x0f, 0x01, 0x10, 0x03, lvl, r, g, b, 0x02, 0x01, byte11, cs}

	ret, _, _ := hidD_SetFeature.Call(uintptr(handle), uintptr(unsafe.Pointer(&payload[0])), uintptr(len(payload)))
	if ret == 0 {
		return fmt.Errorf("falha ao enviar comando HID de brilho")
	}

	a.lastUpdate = time.Now()
	return nil
}

// GetConnectionInfo returns the current connection mode (Wired/Wireless)
func (a *App) GetConnectionInfo() (string, error) {
	devices, _ := a.queryHIDDevices()
	
	for _, d := range devices {
		vid := d.VID
		pid := d.PID
		prod := strings.ToLower(d.Product)
		
		// Detection for both 258A (Primary) and 1D57 (Beken/Delux New Revisions)
		if vid == 0x258a || vid == 0x1d57 {
			if strings.Contains(prod, "receiver") || strings.Contains(prod, "wireless") || strings.Contains(prod, "dongle") || pid == 0xfa60 {
				return "2.4G Wireless", nil
			}
			if strings.Contains(prod, "mouse") || strings.Contains(prod, "m800") || pid == 0xfa7d {
				return "USB Wired", nil
			}
		}
	}
	return "No Device Found", nil
}

// ForceRescan re-initializes the device communication path
func (a *App) ForceRescan() string {
	a.mousePath = ""
	a.mousePath = a.findPath()
	if a.mousePath == "" {
		return "Disconnected"
	}
	info, _ := a.GetConnectionInfo()
	return info
}

// GetMemoryUsage returns the current RAM usage in MB
func (a *App) GetMemoryUsage() float64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	
	// Aggressive memory release during idle telemetry checks
	if m.Alloc > 10*1024*1024 {
		debug.FreeOSMemory()
		runtime.GC()
	}
	
	return float64(m.Alloc) / 1024 / 1024
}

func (a *App) SetBrightness(level int, rIn int, gIn int, bIn int) error {
	a.syncMutex.Lock()
	if a.isSyncing {
		a.syncMutex.Unlock()
		a.StopMusicSync()
		a.syncMutex.Lock()
	}
	defer a.syncMutex.Unlock()

	return a.sendBrightness(level, byte(rIn), byte(gIn), byte(bIn))
}

func (a *App) StartMusicSync(sensitivity float64, mode int, baseR, baseG, baseB int) error {
	a.syncMutex.Lock()
	defer a.syncMutex.Unlock()

	if a.isSyncing {
		return nil // Active audio pipeline already established
	}

	connType, _ := a.GetConnectionInfo()
	delayLimit := 80 * time.Millisecond
	if connType == "USB Wired" {
		delayLimit = 20 * time.Millisecond // Muito mais rápido via cabo (50 fps+)
	}

	a.baseR = byte(baseR)
	a.baseG = byte(baseG)
	a.baseB = byte(baseB)

	ctx, err := malgo.InitContext(nil, malgo.ContextConfig{}, nil)
	if err != nil {
		return fmt.Errorf("audio subsystem initialization failure: %v", err)
	}
	a.syncCtx = ctx

	deviceConfig := malgo.DefaultDeviceConfig(malgo.Capture)
	deviceConfig.Capture.Format = malgo.FormatS16
	deviceConfig.Capture.Channels = 1
	deviceConfig.SampleRate = 44100

	onRec := func(pOutput, pInput []byte, frameCount uint32) {
		if len(pInput) == 0 {
			return
		}

		samples := unsafe.Slice((*int16)(unsafe.Pointer(&pInput[0])), frameCount)
		maxAmp := 0.0
		for _, s := range samples {
			amp := math.Abs(float64(s) / 32768.0)
			if amp > maxAmp {
				maxAmp = amp
			}
		}

		if maxAmp > sensitivity && maxAmp < 0.99 && time.Since(a.lastUpdate) > delayLimit {
			var r, g, b byte

			switch mode {
			case 1: // STATIC SYNC (Variable brightness)
				var level int
				switch {
				case maxAmp >= 0.90: level = 0xa8
				case maxAmp >= 0.75: level = 0xa6
				case maxAmp >= 0.60: level = 0xa4
				case maxAmp >= 0.45: level = 0xa2
				default: level = 0xa1
				}
				a.sendBrightness(level, a.baseR, a.baseG, a.baseB)


			case 2: // RANDOM COLOR SYNC
				r, g, b = byte(rand.Intn(256)), byte(rand.Intn(256)), byte(rand.Intn(256))
				a.sendColor(r, g, b)


			case 3: // HEATMAP SYNC (Visual Intensity)
				switch {
				case maxAmp >= 0.90: r, g, b = 0xff, 0x00, 0x00
				case maxAmp >= 0.70: r, g, b = 0xff, 0xaa, 0x00
				case maxAmp >= 0.50: r, g, b = 0x44, 0xd6, 0x2c
				default: r, g, b = 0x00, 0x00, 0xff
				}
				a.sendColor(r, g, b)
			}
		}
	}

	device, err := malgo.InitDevice(ctx.Context, deviceConfig, malgo.DeviceCallbacks{Data: onRec})
	if err != nil {
		ctx.Uninit()
		return fmt.Errorf("hardware audio capture device assignment failed: %v", err)
	}

	err = device.Start()
	if err != nil {
		device.Uninit()
		ctx.Uninit()
		return err
	}

	a.syncDevice = device
	a.isSyncing = true
	return nil
}

func (a *App) StopMusicSync() error {
	a.syncMutex.Lock()
	defer a.syncMutex.Unlock()

	if !a.isSyncing {
		return nil
	}

	if a.syncDevice != nil {
		a.syncDevice.Uninit()
		a.syncDevice = nil
	}
	if a.syncCtx != nil {
		a.syncCtx.Uninit()
		a.syncCtx = nil
	}
	a.isSyncing = false
	return nil
}

func (a *App) UpdateMusicSyncColor(r, g, b int) {
	a.baseR = byte(r)
	a.baseG = byte(g)
	a.baseB = byte(b)
}

func (a *App) SetDPI(activeStage int, mask int, stages []DPIStage) error {
	a.syncMutex.Lock()
	defer a.syncMutex.Unlock()

	if a.mousePath == "" {
		a.mousePath = a.findPath()
		if a.mousePath == "" {
			return fmt.Errorf("mouse não encontrado")
		}
	}

	pathPtr, _ := syscall.UTF16PtrFromString(a.mousePath)
	handle, err := syscall.CreateFile(pathPtr, syscall.GENERIC_WRITE, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	defer syscall.CloseHandle(handle)

	// Base payload from Wireshark string
	baseHex := "04380100013f00010015171f3f630000000000000000000002ff000000ff000000ffff00ffffff00ffffffff4000ffffff030f65"
	payload, _ := hex.DecodeString(baseHex)

	baseSum := 0
	for i := 1; i <= 50; i++ {
		baseSum += int(payload[i])
	}
	origCs := int(payload[51])

	// Update Active Stage (Byte 4) - Expects 0-indexed values
	payload[4] = byte(activeStage)
	// Update Mask of Active Stages (Byte 5)
	payload[5] = byte(mask)

	// Write DPIs and Colors (Up to 8 stages supported by hardware, we write up to len(stages))
	for i := 0; i < len(stages) && i < 8; i++ {
		// DPI Value: byte = (DPI / 50) - 1
		dpiVal := stages[i].Value
		if dpiVal < 50 { dpiVal = 50 }
		if dpiVal > 26000 { dpiVal = 26000 }
		payload[8+i] = byte((dpiVal / 50) - 1)

		// Color Value: Parse Hex
		hexStr := strings.TrimPrefix(stages[i].Color, "#")
		if len(hexStr) == 6 {
			r, _ := strconv.ParseUint(hexStr[0:2], 16, 8)
			g, _ := strconv.ParseUint(hexStr[2:4], 16, 8)
			b, _ := strconv.ParseUint(hexStr[4:6], 16, 8)
			idx := 25 + (i * 3) // First color starts at byte 25
			payload[idx] = byte(r)
			payload[idx+1] = byte(g)
			payload[idx+2] = byte(b)
		}
	}

	newSum := 0
	for i := 1; i <= 50; i++ {
		newSum += int(payload[i])
	}
	
	// Apply Relative Checksum calculation
	diff := newSum - baseSum
	// Normalize negative diff
	checksum := (origCs + diff) % 256
	if checksum < 0 {
		checksum += 256
	}
	payload[51] = byte(checksum)

	ret, _, _ := hidD_SetFeature.Call(uintptr(handle), uintptr(unsafe.Pointer(&payload[0])), uintptr(len(payload)))
	if ret == 0 {
		return fmt.Errorf("DPI hardware memory commit rejected by controller")
	}

	return nil
}

// StartScreenSync initializes the concurrent display observer to map screen aesthetics to hardware LEDs.
func (a *App) StartScreenSync() error {
	a.syncMutex.Lock()
	defer a.syncMutex.Unlock()

	if a.isScreenSyncing {
		return nil // Dispatcher already active
	}

	// Ensure exclusive access to the HID interface by terminating existing sync loops.
	if a.isSyncing {
		a.syncMutex.Unlock()
		a.StopMusicSync()
		a.syncMutex.Lock()
	}

	subCtx, cancel := context.WithCancel(context.Background())
	a.screenSyncCancel = cancel
	a.isScreenSyncing = true

	go func() {
		// Target frequency: ~15 FPS to maintain hardware stability.
		ticker := time.NewTicker(66 * time.Millisecond)
		defer ticker.Stop()

		for {
			select {
			case <-subCtx.Done():
				return
			case <-ticker.C:
				// Optimization: Reducing capture bandwidth from 400x400 to 100x100.
				// Drastically minimizes RAM allocation spikes per tick (15 FPS).
				bounds := screenshot.GetDisplayBounds(0)
				width, height := 100, 100
				x := bounds.Min.X + (bounds.Dx()-width)/2
				y := bounds.Min.Y + (bounds.Dy()-height)/2
				
				img, err := screenshot.CaptureRect(image.Rect(x, y, x+width, y+height))
				if err != nil {
					continue
				}

				// Weighted average calculation against a sampled spatial grid.
				var rSum, gSum, bSum int64
				count := 0
				step := 10 
				for iy := 0; iy < height; iy += step {
					for ix := 0; ix < width; ix += step {
						r, g, b, _ := img.At(ix, iy).RGBA()
						rSum += int64(r >> 8)
						gSum += int64(g >> 8)
						bSum += int64(b >> 8)
						count++
					}
				}

				if count > 0 {
					avgR := byte(rSum / int64(count))
					avgG := byte(gSum / int64(count))
					avgB := byte(bSum / int64(count))
					a.sendColor(avgR, avgG, avgB)
				}
				
				// Explicitly signal the allocator to reclaim buffers if needed.
				// Balancing between CPU overhead of GC and memory footprint.
				if time.Now().Unix()%10 == 0 { // Periodic aggressive release
					debug.FreeOSMemory()
				}
			}
		}
	}()

	return nil
}

// StopScreenSync terminates the active screen observation loop and releases associated handles.
func (a *App) StopScreenSync() error {
	a.syncMutex.Lock()
	defer a.syncMutex.Unlock()

	if !a.isScreenSyncing {
		return nil
	}

	if a.screenSyncCancel != nil {
		a.screenSyncCancel()
		a.screenSyncCancel = nil
	}
	a.isScreenSyncing = false
	return nil
}

func (a *App) SaveProfile(profile ProfileData) error {
	path := fmt.Sprintf("profiles/%s.json", profile.Name)
	bytes, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, bytes, 0644)
}

func (a *App) LoadProfile(name string) (ProfileData, error) {
	var profile ProfileData
	path := fmt.Sprintf("profiles/%s.json", name)
	bytes, err := os.ReadFile(path)
	if err != nil {
		return profile, err
	}
	err = json.Unmarshal(bytes, &profile)
	return profile, err
}

func (a *App) ListProfiles() ([]string, error) {
	files, err := os.ReadDir("profiles")
	if err != nil {
		return nil, err
	}
	var names []string
	for _, f := range files {
		if !f.IsDir() && strings.HasSuffix(f.Name(), ".json") {
			names = append(names, strings.TrimSuffix(f.Name(), ".json"))
		}
	}
	return names, nil
}

func (a *App) ApplyProfile(profile ProfileData) error {
	// 1. Sync DPI (Report 04)
	err := a.SetDPI(profile.ActiveDPI, 0x3f, profile.DPIStages)
	if err != nil {
		return err
	}

	// 2. Sync Lighting (Report 05)
	hexColor := strings.TrimPrefix(profile.Color, "#")
	r, _ := strconv.ParseUint(hexColor[0:2], 16, 8)
	g, _ := strconv.ParseUint(hexColor[2:4], 16, 8)
	b, _ := strconv.ParseUint(hexColor[4:6], 16, 8)
	
	err = a.SetEffect(profile.LightMode, profile.LightSpeed, int(r), int(g), int(b))
	if err != nil {
		return err
	}

	// 3. Sync Buttons (Report 08)
	if len(profile.Buttons) > 0 {
		err = a.SetButtonMapping(profile.Buttons)
		if err != nil {
			return err
		}
	}

	return nil
}
