import glob
import os
import shutil

import libcalamares


def pretty_name():
    return "Configuring BlockHost"


def chosen_mode():
    gs = libcalamares.globalstorage
    for key in ("packagechooser_displaymode", "packagechooser_packagechooser@displaymode"):
        value = gs.value(key)
        if isinstance(value, (list, tuple)):
            value = ",".join(str(v) for v in value)
        if value:
            for part in str(value).split(","):
                part = part.strip()
                if part in ("screen", "headless"):
                    return part
    return "screen"


def run():
    root = libcalamares.globalstorage.value("rootMountPoint")
    if not root:
        return ("No root mount point", "The target system is not mounted.")
    mode = chosen_mode()
    os.makedirs(os.path.join(root, "etc/blockhost"), exist_ok=True)
    with open(os.path.join(root, "etc/blockhost/display"), "w") as f:
        f.write(mode + "\n")
    libcalamares.utils.debug("BlockHost display mode: " + mode)
    action = "enable" if mode == "screen" else "disable"
    libcalamares.utils.target_env_call(["systemctl", action, "blockhost-ui.service"])

    for rel in (
        "etc/calamares",
        "usr/lib/calamares/modules/blockhostmode",
        "usr/lib/blockhost/installer-session",
        "usr/lib/blockhost/openbox.xml",
        "usr/lib/systemd/system/blockhost-installer.service",
        "etc/systemd/system/multi-user.target.wants/blockhost-installer.service",
    ):
        path = os.path.join(root, rel)
        if os.path.isdir(path) and not os.path.islink(path):
            shutil.rmtree(path, ignore_errors=True)
        elif os.path.lexists(path):
            os.remove(path)

    if not glob.glob(os.path.join(root, "boot/vmlinuz-*")):
        for src in glob.glob("/run/live/medium/live/vmlinuz*"):
            name = os.path.basename(src)
            if name == "vmlinuz":
                continue
            shutil.copy2(src, os.path.join(root, "boot", name))
    return None
