import { mdiCellphone, mdiMonitor, mdiTablet } from '@mdi/js';

/**
 * The icon for what kind of device a name tells: a device names itself by its
 * system and browser when it pairs ("iPhone Safari", "Windows Chrome (PWA)").
 */
export function deviceKindIcon(name: string): string {
	if (/iPhone|Android/.test(name)) return mdiCellphone;
	if (/iPad/.test(name)) return mdiTablet;
	return mdiMonitor;
}

/** A name the client package gives a device: its system, then its browser. */
const SYSTEM_FIRST = /^(?:iPhone|iPad|Android|Mac|Windows|Linux|Device) (.+)$/;

/**
 * A pairing's name without the system it starts with: "Chrome" of "Mac Chrome",
 * "Safari (PWA)" of "iPhone Safari (PWA)", for a list under the device's own
 * name, which says the system already. A name an app gave otherwise is kept whole.
 */
export function browserName(name: string): string {
	return SYSTEM_FIRST.exec(name)?.[1] ?? name;
}
