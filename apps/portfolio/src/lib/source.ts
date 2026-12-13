// The public repository: each case study links to its own directory there.
// One place to change if the project moves.
export const SOURCE_URL = 'https://github.com/Rezillien/homelab-platform';

export function sourceTree(dir = ''): string {
	return dir ? `${SOURCE_URL}/tree/main/${dir}` : SOURCE_URL;
}
