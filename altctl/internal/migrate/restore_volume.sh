#!/bin/sh
# Replaces the contents of a volume with those of a tar.gz archive. The
# archive is extracted next to the current data, which is only renamed aside
# once extraction succeeded, so a bad archive or a failure during the swap
# leaves the current data in place. Runs in a busybox container.
#
# Usage: restore_volume.sh <volume directory> <archive>
set -u

root=$1
archive=$2

# The directory that exists tells how far a swap got:
#   partial  current data is being moved aside; the volume holds only old entries
#   old      all of it is aside; anything else in the volume came from the archive
#   trash    the new data is complete
new=$root/.altctl-restore-new
partial=$root/.altctl-restore-old.partial
old=$root/.altctl-restore-old
trash=$root/.altctl-restore-trash

fail() {
	echo "$*" >&2
	exit 1
}

move_entries() {
	for entry in "$1"/* "$1"/.[!.]* "$1"/..?*; do
		[ -e "$entry" ] || [ -L "$entry" ] || continue
		case $entry in
		"$new" | "$partial" | "$old" | "$trash") continue ;;
		esac
		mv "$entry" "$2/" || return 1
	done
}

copy_owner_and_mode() {
	chown "$(stat -c %u:%g "$1")" "$2" && chmod "$(stat -c %a "$1")" "$2"
}

# Returns the volume to its state before the swap, wherever the swap stopped.
undo_swap() {
	if [ -d "$old" ]; then
		mkdir -p "$new" && move_entries "$root" "$new" &&
			copy_owner_and_mode "$old" "$root" && mv "$old" "$partial" || return 1
	fi
	if [ -d "$partial" ]; then
		move_entries "$partial" "$root" && rmdir "$partial" || return 1
	fi
	rm -rf "$new"
}

swap() {
	mkdir "$partial" && move_entries "$root" "$partial" &&
		copy_owner_and_mode "$root" "$partial" && mv "$partial" "$old" &&
		copy_owner_and_mode "$new" "$root" && move_entries "$new" "$root" &&
		mv "$old" "$trash"
}

stuck="could not put the previous data back; it is in ${old##*/}* inside the volume"

rm -rf "$trash" || fail "could not clean up after an earlier restore; the volume was not changed"
undo_swap || fail "an earlier restore was interrupted: $stuck"

mkdir "$new" || fail "could not create a work directory; the volume was not changed"
if ! tar xzpf "$archive" -C "$new"; then
	rm -rf "$new"
	fail "the backup could not be extracted; the volume was not changed"
fi
if [ -z "$(ls -A "$new")" ] && [ "$(ls -A "$root")" != "${new##*/}" ]; then
	rm -rf "$new"
	fail "the backup holds no files but the volume does; the volume was not changed"
fi

if ! swap; then
	undo_swap || fail "the restore failed: $stuck"
	fail "the restore failed; the volume was not changed"
fi
rm -rf "$new" "$trash" || fail "the volume was restored, but the previous data could not be deleted from ${trash##*/}"
