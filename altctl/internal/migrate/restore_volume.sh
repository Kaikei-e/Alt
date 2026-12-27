#!/bin/sh
# Replaces a volume's contents with a tar.gz archive's, or leaves them as they were. Runs in busybox.
set -u

root=$1    # the volume's directory
archive=$2 # the tar.gz file

# Which of these directories exists tells the next restore how far a swap got.
new=$root/.altctl-restore-new             # the extracted archive
partial=$root/.altctl-restore-old.partial # current data is moving in here; the volume holds only old entries
old=$root/.altctl-restore-old             # all of it is in here; the rest of the volume came from the archive
trash=$root/.altctl-restore-trash         # the same, once the new data is complete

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

# Returns the volume to its state before the swap, wherever the swap stopped.
undo_swap() {
	if [ -d "$old" ]; then
		mkdir -p "$new" && move_entries "$root" "$new" && mv "$old" "$partial" || return 1
	fi
	if [ -d "$partial" ]; then
		move_entries "$partial" "$root" && rmdir "$partial" || return 1
	fi
	rm -rf "$new"
}

# $root keeps its owner and mode: busybox tar does not apply the archived ones to $new.
swap() {
	mkdir "$partial" && move_entries "$root" "$partial" && mv "$partial" "$old" &&
		move_entries "$new" "$root" && mv "$old" "$trash"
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
