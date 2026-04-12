package ebs

import (
	"bytes"
	"text/template"
)

// SimpleMountScript generates a bash script for formatting and mounting a single volume.
func SimpleMountScript(volumeID, deviceName, mountPoint, filesystem string) (string, error) {
	data := struct {
		VolumeID   string
		DeviceName string
		MountPoint string
		Filesystem string
	}{
		VolumeID:   singleQuote(volumeID),
		DeviceName: singleQuote(deviceName),
		MountPoint: singleQuote(mountPoint),
		Filesystem: singleQuote(filesystem),
	}

	return renderTemplate("simple-mount", simpleMountTmpl, data)
}

// DiscoveryScript generates a bash script for discovering storage configuration.
func DiscoveryScript() (string, error) {
	return discoveryScriptContent, nil
}

// CleanupScript generates a bash script for cleaning up storage configuration.
func CleanupScript(mountPoints []string) (string, error) {
	quoted := make([]string, len(mountPoints))
	for i, mp := range mountPoints {
		quoted[i] = singleQuote(mp)
	}

	data := struct {
		MountPoints []string
	}{
		MountPoints: quoted,
	}

	return renderTemplate("cleanup", cleanupTmpl, data)
}

func renderTemplate(name, tmplStr string, data any) (string, error) {
	tmpl, err := template.New(name).Parse(tmplStr)
	if err != nil {
		return "", err
	}

	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, data); err != nil {
		return "", err
	}

	return buf.String(), nil
}

const simpleMountTmpl = `#!/bin/bash
set -euo pipefail

VOLUME_ID={{.VolumeID}}
REQUESTED_DEV={{.DeviceName}}
MOUNT_POINT={{.MountPoint}}
FS_TYPE={{.Filesystem}}

echo "=== EBS Simple Mount Setup ==="
echo "Volume ID: $VOLUME_ID"
echo "Requested device: $REQUESTED_DEV"
echo "Mount point: $MOUNT_POINT"
echo "Filesystem: $FS_TYPE"

# Wait for device to appear with retries.
echo "Waiting for device..."

# Strip vol- prefix and dashes for serial matching.
VOL_SERIAL=$(echo "$VOLUME_ID" | sed 's/^vol-/vol/' | tr -d '-')

ACTUAL_DEV=""
MAX_ATTEMPTS=15
ATTEMPT=0

while [ -z "$ACTUAL_DEV" ] && [ "$ATTEMPT" -lt "$MAX_ATTEMPTS" ]; do
    ATTEMPT=$((ATTEMPT + 1))
    [ "$ATTEMPT" -gt 1 ] && echo "Retry $ATTEMPT/$MAX_ATTEMPTS..."
    sleep 2
    udevadm settle || true

    # Method 1: NVMe serial match via nvme CLI (Nitro instances).
    if command -v nvme &>/dev/null; then
        for nvme_dev in /dev/nvme*n1; do
            [ -e "$nvme_dev" ] || continue
            serial=$(nvme id-ctrl "$nvme_dev" 2>/dev/null | grep -i '^sn' | awk '{print $NF}' | tr -d ' ')
            if [ "$serial" = "$VOL_SERIAL" ]; then
                ACTUAL_DEV="$nvme_dev"
                echo "Found volume at $ACTUAL_DEV (NVMe serial match)"
                break
            fi
        done
    fi

    # Method 2: ebsnvme-id tool.
    if [ -z "$ACTUAL_DEV" ] && command -v ebsnvme-id &>/dev/null; then
        for nvme_dev in /dev/nvme*n1; do
            [ -e "$nvme_dev" ] || continue
            mapped_vol=$(ebsnvme-id -v "$nvme_dev" 2>/dev/null || true)
            if echo "$mapped_vol" | grep -q "$VOLUME_ID"; then
                ACTUAL_DEV="$nvme_dev"
                echo "Found volume at $ACTUAL_DEV (ebsnvme-id match)"
                break
            fi
        done
    fi

    # Method 3: lsblk serial match (works without nvme CLI).
    if [ -z "$ACTUAL_DEV" ] && command -v lsblk &>/dev/null; then
        while IFS= read -r line; do
            dev=$(echo "$line" | awk '{print $1}')
            serial=$(echo "$line" | awk '{print $2}' | tr -d ' ')
            if [ "$serial" = "$VOL_SERIAL" ]; then
                ACTUAL_DEV="/dev/$dev"
                echo "Found volume at $ACTUAL_DEV (lsblk serial match)"
                break
            fi
        done < <(lsblk -dn -o NAME,SERIAL 2>/dev/null)
    fi

    # Method 4: /dev/disk/by-id symlinks.
    if [ -z "$ACTUAL_DEV" ]; then
        for link in /dev/disk/by-id/*"${VOL_SERIAL}"*; do
            [ -e "$link" ] || continue
            ACTUAL_DEV=$(readlink -f "$link")
            echo "Found volume at $ACTUAL_DEV (disk/by-id symlink match)"
            break
        done
    fi

    # Method 5: requested device name directly (non-Nitro instances).
    if [ -z "$ACTUAL_DEV" ] && [ -b "$REQUESTED_DEV" ]; then
        ACTUAL_DEV="$REQUESTED_DEV"
        echo "Using requested device $ACTUAL_DEV directly"
    fi
done

if [ -z "$ACTUAL_DEV" ]; then
    echo "ERROR: Could not find device for volume $VOLUME_ID after $MAX_ATTEMPTS attempts" >&2
    echo "Debug info:" >&2
    ls -la /dev/nvme* 2>/dev/null >&2 || echo "  No NVMe devices found" >&2
    ls -la /dev/xvd* 2>/dev/null >&2 || echo "  No xvd devices found" >&2
    ls -la /dev/disk/by-id/ 2>/dev/null >&2 || echo "  No /dev/disk/by-id/ entries" >&2
    lsblk -o NAME,SERIAL,SIZE,TYPE 2>/dev/null >&2 || true
    exit 1
fi

# Safety: verify the device is not the root volume and not already mounted.
ROOT_DEV=$(findmnt -n -o SOURCE / 2>/dev/null | head -1 || echo "")
if [ "$ACTUAL_DEV" = "$ROOT_DEV" ] || [[ "$ROOT_DEV" == "$ACTUAL_DEV"* ]]; then
    echo "ERROR: Device $ACTUAL_DEV appears to be the root volume — aborting" >&2
    exit 1
fi

if findmnt -n "$ACTUAL_DEV" &>/dev/null; then
    EXISTING_MOUNT=$(findmnt -n -o TARGET "$ACTUAL_DEV" | head -1)
    if [ "$EXISTING_MOUNT" = "$MOUNT_POINT" ]; then
        echo "Device $ACTUAL_DEV already mounted at $MOUNT_POINT — skipping"
        exit 0
    fi
    echo "ERROR: Device $ACTUAL_DEV is already mounted at $EXISTING_MOUNT" >&2
    exit 1
fi

# Create filesystem (idempotent — check blkid first).
EXISTING_FS=$(blkid -s TYPE -o value "$ACTUAL_DEV" 2>/dev/null || true)
if [ -z "$EXISTING_FS" ]; then
    echo "Creating $FS_TYPE filesystem on $ACTUAL_DEV..."
    if [ "$FS_TYPE" = "xfs" ]; then
        mkfs.xfs "$ACTUAL_DEV"
    else
        mkfs.ext4 "$ACTUAL_DEV"
    fi
    echo "Filesystem created"
else
    echo "Device already has filesystem: $EXISTING_FS (skipping mkfs)"
fi

# Create mount point and mount.
mkdir -p "$MOUNT_POINT"
if ! findmnt -n "$MOUNT_POINT" &>/dev/null; then
    mount "$ACTUAL_DEV" "$MOUNT_POINT"
    echo "Mounted at $MOUNT_POINT"
else
    echo "Already mounted at $MOUNT_POINT"
fi

# Add UUID-based fstab entry (idempotent).
UUID=$(blkid -s UUID -o value "$ACTUAL_DEV")
if [ -n "$UUID" ]; then
    if ! grep -q "UUID=$UUID" /etc/fstab; then
        echo "UUID=$UUID $MOUNT_POINT $FS_TYPE defaults,nofail 0 2" >> /etc/fstab
        echo "Added fstab entry (UUID=$UUID)"
    else
        echo "fstab entry already exists for UUID=$UUID"
    fi
else
    echo "WARNING: Could not determine UUID for $ACTUAL_DEV — no fstab entry added" >&2
fi

echo "=== Setup complete ==="
echo "Device: $ACTUAL_DEV"
echo "Mount: $MOUNT_POINT"
echo "Filesystem: $FS_TYPE"
echo "UUID: ${UUID:-unknown}"
`

const discoveryScriptContent = `#!/bin/bash
set -euo pipefail

echo "{"

# Filesystems.
echo '  "filesystems": ['
FIRST=true
while IFS= read -r line; do
    dev=$(echo "$line" | awk '{print $1}')
    size=$(echo "$line" | awk '{print $2}')
    used=$(echo "$line" | awk '{print $3}')
    avail=$(echo "$line" | awk '{print $4}')
    pct=$(echo "$line" | awk '{print $5}')
    mp=$(echo "$line" | awk '{print $6}')
    fs=$(findmnt -n -o FSTYPE "$mp" 2>/dev/null || echo "unknown")

    # Try to map device to EBS volume ID.
    vol_id=""
    if [[ "$dev" == /dev/nvme* ]] && command -v nvme &>/dev/null; then
        serial=$(nvme id-ctrl "$dev" 2>/dev/null | grep -i '^sn' | awk '{print $NF}' | tr -d ' ' || true)
        if [ -n "$serial" ]; then
            # Convert serial back to vol-xxxx format.
            vol_id="vol-${serial#vol}"
        fi
    fi

    [ "$FIRST" = true ] && FIRST=false || echo ","
    printf '    {"device":"%s","mount_point":"%s","filesystem":"%s","size":"%s","used":"%s","available":"%s","use_percent":"%s","volume_id":"%s"}' \
        "$dev" "$mp" "$fs" "$size" "$used" "$avail" "$pct" "$vol_id"
done < <(df -h --output=source,size,used,avail,pcent,target -x tmpfs -x devtmpfs -x squashfs 2>/dev/null | tail -n +2)
echo ""
echo "  ],"

# RAID arrays.
echo '  "raid_arrays": ['
FIRST=true
if [ -f /proc/mdstat ]; then
    while IFS= read -r md_dev; do
        [ -b "$md_dev" ] || continue
        if command -v mdadm &>/dev/null; then
            level=$(mdadm --detail "$md_dev" 2>/dev/null | grep "Raid Level" | awk '{print $NF}' || echo "unknown")
            state=$(mdadm --detail "$md_dev" 2>/dev/null | grep "State :" | awk -F: '{print $2}' | xargs || echo "unknown")
            devices=$(mdadm --detail "$md_dev" 2>/dev/null | grep "/dev/" | grep -v "$md_dev" | awk '{print $NF}' | tr '\n' ',' | sed 's/,$//')

            [ "$FIRST" = true ] && FIRST=false || echo ","
            printf '    {"device":"%s","level":"%s","state":"%s","devices":[%s]}' \
                "$md_dev" "$level" "$state" "$(echo "$devices" | sed 's/[^,]*/"&"/g')"
        fi
    done < <(grep "^md" /proc/mdstat | awk '{print "/dev/"$1}')
fi
echo ""
echo "  ],"

# LVM.
echo '  "lvm_groups": ['
FIRST=true
if command -v vgs &>/dev/null; then
    while IFS= read -r vg_name; do
        [ -z "$vg_name" ] && continue
        vg_size=$(vgs --noheadings -o vg_size "$vg_name" 2>/dev/null | xargs || echo "unknown")

        [ "$FIRST" = true ] && FIRST=false || echo ","
        printf '    {"vg_name":"%s","vg_size":"%s","logical_volumes":[' "$vg_name" "$vg_size"

        LV_FIRST=true
        while IFS= read -r lv_line; do
            lv_name=$(echo "$lv_line" | awk '{print $1}')
            lv_size=$(echo "$lv_line" | awk '{print $2}')
            [ -z "$lv_name" ] && continue

            lv_path="/dev/$vg_name/$lv_name"
            lv_mount=$(findmnt -n -o TARGET "$lv_path" 2>/dev/null || echo "")

            [ "$LV_FIRST" = true ] && LV_FIRST=false || printf ","
            printf '{"lv_name":"%s","lv_size":"%s","mount_point":"%s"}' "$lv_name" "$lv_size" "$lv_mount"
        done < <(lvs --noheadings -o lv_name,lv_size "$vg_name" 2>/dev/null)

        echo "]}"
    done < <(vgs --noheadings -o vg_name 2>/dev/null | xargs -n1)
fi
echo ""
echo "  ]"

echo "}"
`

const cleanupTmpl = `#!/bin/bash
set -euo pipefail

echo "=== EBS Storage Cleanup ==="

{{range .MountPoints}}
MOUNT={{.}}
echo "Unmounting $MOUNT..."
if findmnt -n "$MOUNT" &>/dev/null; then
    # Kill processes using the mount point.
    fuser -km "$MOUNT" 2>/dev/null || true
    sleep 1
    umount "$MOUNT" 2>/dev/null || true
    # Verify unmount succeeded; retry with force if needed.
    if findmnt -n "$MOUNT" &>/dev/null; then
        echo "First unmount attempt failed, retrying with force..."
        fuser -km "$MOUNT" 2>/dev/null || true
        sleep 2
        umount -f "$MOUNT" 2>/dev/null || true
    fi
    if findmnt -n "$MOUNT" &>/dev/null; then
        echo "WARNING: $MOUNT is still mounted — using lazy unmount as last resort" >&2
        umount -l "$MOUNT"
    fi
    if findmnt -n "$MOUNT" &>/dev/null; then
        echo "ERROR: Failed to unmount $MOUNT" >&2
        exit 1
    fi
    echo "Unmounted $MOUNT"
else
    echo "$MOUNT is not mounted — skipping"
fi

# Remove fstab entry.
if grep -q "$MOUNT" /etc/fstab; then
    sed -i "\|$MOUNT|d" /etc/fstab
    echo "Removed fstab entry for $MOUNT"
fi
{{end}}

echo "=== Cleanup complete ==="
`
