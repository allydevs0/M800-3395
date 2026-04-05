import hid
import sys

VENDOR_ID = 0x1d57
PID       = 0xfa60

def parse_color(hex_str):
    h = hex_str.lstrip("#")
    return int(h[0:2], 16), int(h[2:4], 16), int(h[4:6], 16)

r, g, b = parse_color(sys.argv[1] if len(sys.argv) > 1 else "ff0000")

for info in hid.enumerate(VENDOR_ID, PID):
    print(f"path={info['path']}  usage_page={hex(info['usage_page'])}")
    try:
        dev = hid.device()
        dev.open_path(info['path'])
        dev.set_nonblocking(1)
        # tenta ler primeiro para ver se consegue acesso
        data = dev.get_feature_report(5, 13)
        print(f"  -> leu: {bytes(data).hex()}")
        dev.close()
    except Exception as e:
        print(f"  -> erro: {e}")