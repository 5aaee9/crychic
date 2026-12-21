"""Write the .DS_Store that lays out the disk image's Finder window.

Run it right after adding .background/background.tiff to the empty volume:
Finder finds the picture by catalog node IDs, read here from the volume.
"""

import struct
import sys
from datetime import UTC, datetime, timedelta

from ds_store import DSStore
from mac_alias import ALIAS_FIXED_DISK, ALIAS_KIND_FILE, Alias, TargetInfo, VolumeInfo

WIDTH, HEIGHT = 640, 400
TITLE_BAR = 32
ICON_SIZE = 128
ICON_Y = 180

volume_path, store_path = sys.argv[1:]

with open(volume_path, "rb") as volume:
    volume.seek(1024)
    header = volume.read(512)
(created,) = struct.unpack_from(">I", header, 16)
files, folders = struct.unpack_from(">II", header, 32)
(next_id,) = struct.unpack_from(">I", header, 64)
if (files, folders) != (1, 1):
    sys.exit(
        f"want only the background on the volume, got {files} files, {folders} folders"
    )

created = datetime(1904, 1, 1, tzinfo=UTC) + timedelta(seconds=created)
alias = Alias(
    volume=VolumeInfo(
        "Crychic",
        created,
        b"H+",
        ALIAS_FIXED_DISK,
        0,
        b"\0\0",
        posix_path="/Volumes/Crychic",
    ),
    target=TargetInfo(
        ALIAS_KIND_FILE,
        "background.tiff",
        next_id - 2,
        next_id - 1,
        created,
        b"\0\0\0\0",
        b"\0\0\0\0",
        folder_name=".background",
        carbon_path="Crychic:.background:background.tiff",
        posix_path="/.background/background.tiff",
    ),
)

with DSStore.open(store_path, "w+") as store:
    store["."]["vSrn"] = ("long", 1)
    store["."]["bwsp"] = {
        "ContainerShowSidebar": False,
        "PreviewPaneVisibility": False,
        "ShowPathbar": False,
        "ShowSidebar": False,
        "ShowStatusBar": False,
        "ShowTabView": False,
        "ShowToolbar": False,
        "SidebarWidth": 180,
        "WindowBounds": f"{{{{200, 400}}, {{{WIDTH}, {HEIGHT + TITLE_BAR}}}}}",
    }
    store["."]["icvl"] = ("type", b"icnv")
    store["."]["icvp"] = {
        "arrangeBy": "none",
        "backgroundColorBlue": 1.0,
        "backgroundColorGreen": 1.0,
        "backgroundColorRed": 1.0,
        "backgroundImageAlias": alias.to_bytes(),
        "backgroundType": 2,
        "gridOffsetX": 0.0,
        "gridOffsetY": 0.0,
        "gridSpacing": 100.0,
        "iconSize": float(ICON_SIZE),
        "labelOnBottom": True,
        "scrollPositionX": 0.0,
        "scrollPositionY": 0.0,
        "showIconPreview": False,
        "showItemInfo": False,
        "textSize": 16.0,
        "viewOptionsVersion": 1,
    }
    store["Crychic.app"]["Iloc"] = (173, ICON_Y)
    store["Applications"]["Iloc"] = (467, ICON_Y)
    # Below the window, for users who show hidden files.
    for name in (".background", ".DS_Store"):
        store[name]["Iloc"] = (ICON_SIZE, HEIGHT + 200)
