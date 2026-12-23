import os
import struct
import zlib

HERE = os.path.dirname(os.path.abspath(__file__))
GREEN, WHITE, GREY = (0x5F, 0xAE, 0x3E), (0xE6, 0xE6, 0xE6), (0x8A, 0x8A, 0x8A)


def png(path, size, blocks, background):
    channels = 3 if background else 4
    rows = []
    for y in range(size):
        row = bytearray((bytes(background) if background else b"\0\0\0\0") * size)
        for bx, by, side, colour in blocks:
            if by <= y < by + side:
                pixel = bytes(colour) + (b"" if background else b"\xff")
                row[bx * channels:(bx + side) * channels] = pixel * side
        rows.append(b"\0" + bytes(row))
    head = struct.pack(">IIBBBBB", size, size, 8, 2 if background else 6, 0, 0, 0)
    with open(path, "wb") as f:
        f.write(b"\x89PNG\r\n\x1a\n")
        for kind, data in ((b"IHDR", head), (b"IDAT", zlib.compress(b"".join(rows), 9)), (b"IEND", b"")):
            f.write(struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data)))


def logo(size, margin, last):
    gap = size // 32
    side = (size - 2 * margin - gap) // 2
    far = margin + side + gap
    return [(margin, margin, side, GREEN), (far, margin, side, last), (margin, far, side, GREY), (far, far, side, GREEN)]


assets = os.path.join(HERE, "Assets.xcassets")
png(os.path.join(assets, "AppIcon.appiconset", "icon.png"), 1024, logo(1024, 232, WHITE), (0x12, 0x12, 0x12))
for scale in (2, 3):
    side = 96 * scale
    png(os.path.join(assets, "LaunchLogo.imageset", f"logo-light@{scale}x.png"), side, logo(side, 0, (0x1A, 0x1A, 0x1A)), None)
    png(os.path.join(assets, "LaunchLogo.imageset", f"logo-dark@{scale}x.png"), side, logo(side, 0, WHITE), None)
