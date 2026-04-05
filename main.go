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
	hidD_SetFeature = hidDll.MustFindProc("HidD_SetFeature")
)

// Todos os paths Col04 conhecidos — wireless e cabo
var candidatePaths = []string{
	`\\?\HID#VID_1D57&PID_FA60&MI_02&Col04#7&26e2a657&0&0003#{4d1e55b2-f16f-11cf-88cb-001111000030}`,
	`\\?\HID#VID_1D57&PID_FA7D&MI_02&Col04#8&1f84f1d4&0&0003#{4d1e55b2-f16f-11cf-88cb-001111000030}`,
}

func findPath() (string, error) {
	for _, p := range candidatePaths {
		pathPtr, _ := syscall.UTF16PtrFromString(p)
		handle, err := syscall.CreateFile(
			pathPtr,
			syscall.GENERIC_READ|syscall.GENERIC_WRITE,
			syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE,
			nil, syscall.OPEN_EXISTING, 0, 0,
		)
		if err == nil {
			syscall.CloseHandle(handle)
			return p, nil
		}
	}
	return "", fmt.Errorf("mouse não encontrado")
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

func setColor(path string, r, g, b byte) error {
	pathPtr, _ := syscall.UTF16PtrFromString(path)
	handle, err := syscall.CreateFile(
		pathPtr,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE,
		nil, syscall.OPEN_EXISTING, 0, 0,
	)
	if err != nil {
		return fmt.Errorf("abrir: %v", err)
	}
	defer syscall.CloseHandle(handle)

	payload := makePayload(r, g, b)
	fmt.Printf("enviando: %x\n", payload)
	ret, _, err2 := hidD_SetFeature.Call(
		uintptr(handle),
		uintptr(unsafe.Pointer(&payload[0])),
		uintptr(len(payload)),
	)
	fmt.Printf("ret=%d err=%v\n", ret, err2)
	if ret == 0 {
		return fmt.Errorf("rejeitado pelo mouse: %v", err2)
	}
	return nil
}

func parseColor(s string) (byte, byte, byte, error) {
	if len(s) != 6 {
		return 0, 0, 0, fmt.Errorf("cor inválida: use rrggbb")
	}
	n, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("cor inválida")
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
	case h < 60:  r, g, b = c, x, 0
	case h < 120: r, g, b = x, c, 0
	case h < 180: r, g, b = 0, c, x
	case h < 240: r, g, b = 0, x, c
	case h < 300: r, g, b = x, 0, c
	default:      r, g, b = c, 0, x
	}
	return byte((r+m)*255), byte((g+m)*255), byte((b+m)*255)
}

func usage() {
	fmt.Println("uso: m800.exe <comando> [args]")
	fmt.Println("  static <rrggbb>        cor fixa")
	fmt.Println("  rainbow [intervalo_ms] ciclo RGB (padrão: 80ms)")
	fmt.Println("  off                    apagar LED")
}

func main() {
	if len(os.Args) < 2 {
		usage()
		return
	}

	fmt.Println("procurando mouse...")
	path, err := findPath()
	if err != nil {
		fmt.Println("erro:", err)
		os.Exit(1)
	}
	fmt.Println("✓ mouse encontrado")

	switch os.Args[1] {
	case "static":
		if len(os.Args) < 3 {
			fmt.Println("forneça uma cor rrggbb")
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
		fmt.Printf("rainbow rodando (%dms)... Ctrl+C para parar\n", interval)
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