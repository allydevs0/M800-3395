package main

import (
	"fmt"
	"syscall"
)

func main() {
	dll := syscall.MustLoadDLL(`hidapi.dll`)
	// tenta nomes comuns
	names := []string{
		"hid_open", "HidOpen", "hid_Open",
		"hid_send_feature_report", "HidSendFeatureReport",
		"hid_write", "HidWrite",
		"hid_open_path", "HidOpenPath",
	}
	for _, name := range names {
		proc, err := dll.FindProc(name)
		if err == nil {
			fmt.Printf("✓ encontrou: %s addr=%x\n", name, proc.Addr())
		} else {
			fmt.Printf("✗ não tem: %s\n", name)
		}
	}
}