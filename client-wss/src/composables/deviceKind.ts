import { mdiCellphone, mdiMonitor, mdiTablet } from '@mdi/js';
import type { DeviceInfo, MachineInfo } from '@/api/types';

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

/**
 * A pairing's name with its device's before it, "Desk (Windows Chrome)", for a
 * list of an app's pairings, so a device renamed on the Devices page is renamed
 * there too: the pairing keeps the name it gave itself. A device still called
 * what its pairing starts with ("Windows", the server's name for a new one of
 * "Windows Chrome") adds nothing, and one the server does not name is left out.
 */
export function deviceLabel(device: DeviceInfo, machines: readonly MachineInfo[]): string {
	const machine = machines.find((m) => m.id === device.machine)?.name;
	if (!machine || device.name === machine || device.name.startsWith(`${machine} `)) {
		return device.name;
	}
	return `${machine} (${device.name})`;
}
