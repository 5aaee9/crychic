"""Write what an AltStore source says of an IPA, read from the IPA itself.

AltStore refuses an app whose entitlements or privacy descriptions differ
from what its source lists, and offers the first version listed whose
version and build differ from the installed app's.
"""

import json
import plistlib
import struct
import sys
import zipfile
from pathlib import PurePosixPath

LC_CODE_SIGNATURE = 0x1D
CSSLOT_ENTITLEMENTS = 5


def entitlements(binary):
    """The entitlements of a thin 64-bit Mach-O's code signature."""
    magic, _, _, _, ncmds = struct.unpack_from("<IiiII", binary)
    if magic != 0xFEEDFACF:
        raise SystemExit("not a thin 64-bit Mach-O")
    offset = 32
    for _ in range(ncmds):
        cmd, size = struct.unpack_from("<II", binary, offset)
        if cmd == LC_CODE_SIGNATURE:
            signature = struct.unpack_from("<I", binary, offset + 8)[0]
            break
        offset += size
    else:
        return {}
    _, _, count = struct.unpack_from(">III", binary, signature)
    for i in range(count):
        slot, blob = struct.unpack_from(">II", binary, signature + 12 + 8 * i)
        if slot == CSSLOT_ENTITLEMENTS:
            start = signature + blob
            length = struct.unpack_from(">I", binary, start + 4)[0]
            return plistlib.loads(binary[start + 8 : start + length])
    return {}


ipa_path, out_path = sys.argv[1:]
with zipfile.ZipFile(ipa_path) as ipa:
    bundles = sorted(
        {
            PurePosixPath(*PurePosixPath(name).parts[: i + 1])
            for name in ipa.namelist()
            for i, part in enumerate(PurePosixPath(name).parts)
            if part.endswith((".app", ".appex"))
        },
        key=lambda path: len(path.parts),
    )
    app = bundles[0]
    granted, privacy = set(), {}
    for bundle in bundles:
        info = plistlib.loads(ipa.read(str(bundle / "Info.plist")))
        granted |= entitlements(
            ipa.read(str(bundle / info["CFBundleExecutable"]))
        ).keys()
        privacy |= {
            key: value
            for key, value in info.items()
            if key.endswith("UsageDescription")
        }
        if bundle == app:
            main = info

with open(out_path, "w") as out:
    json.dump(
        {
            "bundleIdentifier": main["CFBundleIdentifier"],
            "version": main["CFBundleShortVersionString"],
            "buildVersion": main["CFBundleVersion"],
            "minOSVersion": main["MinimumOSVersion"],
            "appPermissions": {"entitlements": sorted(granted), "privacy": privacy},
        },
        out,
        indent=2,
        sort_keys=True,
    )
