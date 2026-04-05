package main

import (
	"fmt"
	"math"
	"os"
	"strconv"
	"syscall"
	"time"
	"unsafe"
)

var (
	hidDll          = syscall.MustLoadDLL("hid.dll")
	setupApiDll     = syscall.MustLoadDLL("setupapi.dll")
	hidD_SetFeature = hidDll.MustFindProc("HidD_SetFeature")
	hidD_GetAttrib  = hidDll.MustFindProc("HidD_GetAttributes")

	setupDiGetClassDevs        = setupApiDll.MustFindProc("SetupDiGetClassDevsW")
	setupDiEnumDeviceInterfaces = setupApiDll.MustFindProc("SetupDiEnumDeviceInterfaces")
	setupDiGetDeviceInterfaceDetail = setupApiDll.MustFindProc("SetupDiGetDeviceInterfaceDetailW")
	setupDiDestroyDeviceInfoList = setupApiDll.MustFindProc("SetupDiDestroyDeviceInfoList")
)

// GUID para HID
var hidGuid = [16]byte{
	0x4D, 0x1E, 0x55, 0xB2, 0xF1, 0x6F, 0x11, 0xCF,
	0x88, 0xCB, 0x00, 0x11, 0x11, 0x00, 0x00, 0x30,
}

type spDeviceInterfaceData struct {
	cbSize             uint32
	InterfaceClassGuid [16]byte
	Flags              uint32
	Reserved           uintptr
}

type hidAttributes struct {
	Size      uint32
	VendorID  uint16
	ProductID uint16
	Version   uint16
}

const (
	DIGCF_PRESENT         = 0x02
	DIGCF_DEVICEINTERFACE = 0x10
	VENDOR_ID             = 0x1d57
)

// PIDs conhecidos do M800
var knownPIDs = []uint16{0xfa60, 0xfa7d}

func findDevicePath() (string, error) {
	hDevInfo, _, _ := setupDiGetClassDevs.Call(
		uintptr(unsafe.Pointer(&hidGuid)),
		0,
		0,
		DIGCF_PRESENT|DIGCF_DEVICEINTERFACE,
	)
	if hDevInfo == ^uintptr(0) {
		return "", fmt.Errorf("SetupDiGetClassDevs falhou")
	}
	defer setupDiDestroyDeviceInfoList.Call(hDevInfo)

	var ifaceData spDeviceInterfaceData
	ifaceData.cbSize = uint32(unsafe.Sizeof(ifaceData))

	for i := uint32(0); ; i++ {
		ret, _, _ := setupDiEnumDeviceInterfaces.Call(
			hDevInfo,
			0,
			uintptr(unsafe.Pointer(&hidGuid)),
			uintptr(i),
			uintptr(unsafe.Pointer(&ifaceData)),
		)
		if ret == 0 {
			break
		}

		// Descobre tamanho necessário
		var reqSize uint32
		setupDiGetDeviceInterfaceDetail.Call(
			hDevInfo,
			uintptr(unsafe.Pointer(&ifaceData)),
			0,
			0,
			uintptr(unsafe.Pointer(&reqSize)),
			0,
		)
		if reqSize == 0 {
			continue
		}

		// Aloca buffer para o path
		buf := make([]byte, reqSize)
		*(*uint32)(unsafe.Pointer(&buf[0])) = 6 // cbSize = 4+2 (x86)
		ret, _, _ = setupDiGetDeviceInterfaceDetail.Call(
			hDevInfo,
			uintptr(unsafe.Pointer(&ifaceData)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(reqSize),
			0,
			0,
		)
		if ret == 0 {
			continue
		}

		// Path começa no offset 4
		pathBytes := buf[4:]
		pathRunes := make([]uint16, len(pathBytes)/2)
		for j := range pathRunes {
			pathRunes[j] = *(*uint16)(unsafe.Pointer(&pathBytes[j*2]))
		}
		path := syscall.UTF16ToString(pathRunes)

		// Abre para verificar VID/PID
		pathPtr, _ := syscall.UTF16PtrFromString(path)
		handle, err := syscall.CreateFile(
			pathPtr,
			syscall.GENERIC_READ|syscall.GENERIC_WRITE,
			syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE,
			nil,
			syscall.OPEN_EXISTING,
			0,
			0,
		)
		if err != nil {
			continue
		}

		var attrs hidAttributes
		attrs.Size = uint32(unsafe.Sizeof(attrs))
		hidD_GetAttrib.Call(uintptr(handle), uintptr(unsafe.Pointer(&attrs)))

		if attrs.VendorID == VENDOR_ID {
			for _, pid := range knownPIDs {
				if attrs.ProductID == pid {
					// Testa se aceita SetFeature
					payload := []byte{0x05, 0x0f, 0x01, 0x10, 0x01, 0xa8, 0x00, 0x00, 0x00, 0x02, 0x01, 0x01, 0xb3}
					ret, _, _ := hidD_SetFeature.Call(
						uintptr(handle),
						uintptr(unsafe.Pointer(&payload[0])),
						uintptr(len(payload)),
					)
					syscall.CloseHandle(handle)
					if ret != 0 {
						return path, nil
					}
					handle = syscall.InvalidHandle
					break
				}
			}
		}
		if handle != syscall.InvalidHandle {
			syscall.CloseHandle(handle)
		}
	}
	return "", fmt.Errorf("mouse não encontrado — verifique se está conectado")
}

func makePayload(r, g, b byte) []byte {
	sum16 := uint16(r) + uint16(g) + uint16(b)
	carry := byte(sum16 >> 8)
	p := []byte{0x05, 0x0f, 0x01, 0x10, 0x01, 0xa8, r, g, b, 0x02, 0x01, carry, 0x00}
	var cs byte
	for _, v := range p[1:12] {
		cs += v
	}
	p[12] = cs
	return p
}

func setColor(path string, r, g, b byte) error {
	pathPtr, _ := syscall.UTF16PtrFromString(path)
	handle, err := syscall.CreateFile(
		pathPtr,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE,
		nil,
		syscall.OPEN_EXISTING,
		0,
		0,
	)
	if err != nil {
		return fmt.Errorf("erro ao abrir: %v", err)
	}
	defer syscall.CloseHandle(handle)

	payload := makePayload(r, g, b)
	ret, _, _ := hidD_SetFeature.Call(
		uintptr(handle),
		uintptr(unsafe.Pointer(&payload[0])),
		uintptr(len(payload)),
	)
	if ret == 0 {
		return fmt.Errorf("SetFeature falhou")
	}
	return nil
}

func parseColor(s string) (byte, byte, byte, error) {
	if len(s) != 6 {
		return 0, 0, 0, fmt.Errorf("cor inválida: '%s' (use rrggbb)", s)
	}
	n, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("cor inválida: '%s'", s)
	}
	return byte((n >> 16) & 0xFF), byte((n >> 8) & 0xFF), byte(n & 0xFF), nil
}

func hsvToRgb(h, s, v float64) (byte, byte, byte) {
	h = math.Mod(h, 360)
	c := v * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := v - c
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return byte((r + m) * 255), byte((g + m) * 255), byte((b + m) * 255)
}

func usage() {
	fmt.Println("uso: m800.exe <comando> [args]")
	fmt.Println()
	fmt.Println("comandos:")
	fmt.Println("  static <rrggbb>        cor fixa")
	fmt.Println("  rainbow [intervalo_ms] ciclo RGB (padrão: 80ms)")
	fmt.Println("  off                    apagar LED")
	fmt.Println()
	fmt.Println("exemplos:")
	fmt.Println("  m800.exe static ff0000")
	fmt.Println("  m800.exe static ffffff")
	fmt.Println("  m800.exe rainbow")
	fmt.Println("  m800.exe rainbow 150")
	fmt.Println("  m800.exe off")
}

func main() {
	if len(os.Args) < 2 {
		usage()
		return
	}

	fmt.Println("procurando mouse...")
	path, err := findDevicePath()
	if err != nil {
		fmt.Println("erro:", err)
		os.Exit(1)
	}
	fmt.Println("✓ mouse encontrado")

	switch os.Args[1] {

	case "static":
		if len(os.Args) < 3 {
			fmt.Println("forneça uma cor em formato rrggbb")
			return
		}
		r, g, b, err := parseColor(os.Args[2])
		if err != nil {
			fmt.Println(err)
			return
		}
		if err := setColor(path, r, g, b); err != nil {
			fmt.Println("erro:", err)
			os.Exit(1)
		}
		fmt.Printf("✓ cor aplicada: #%02x%02x%02x\n", r, g, b)

	case "off":
		if err := setColor(path, 0, 0, 0); err != nil {
			fmt.Println("erro:", err)
			os.Exit(1)
		}
		fmt.Println("✓ LED apagado")

	case "rainbow":
		interval := 80
		if len(os.Args) >= 3 {
			if v, err := strconv.Atoi(os.Args[2]); err == nil && v > 0 {
				interval = v
			}
		}
		fmt.Printf("rainbow rodando (intervalo: %dms)... Ctrl+C para parar\n", interval)
		hue := 0.0
		for {
			r, g, b := hsvToRgb(hue, 1.0, 1.0)
			if err := setColor(path, r, g, b); err != nil {
				fmt.Println("erro:", err)
				return
			}
			hue += 2
			if hue >= 360 {
				hue = 0
			}
			time.Sleep(time.Duration(interval) * time.Millisecond)
		}

	default:
		fmt.Printf("comando desconhecido: %s\n\n", os.Args[1])
		usage()
	}
}