/** What RenameDialog names. */
export interface RenameTarget {
	name: string;
	rename: (name: string) => Promise<unknown>;
}
