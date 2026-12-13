// What the site shows besides the case studies: the contact links and the
// pages that aren't projects. Change these for your own site.
export interface Link {
	label: string;
	text: string;
	href: string;
}

export const contact: Link[] = [
	{ label: 'Site', text: 'kazior.dev', href: 'https://kazior.dev' },
	{ label: 'GitHub', text: 'github.com/Rezillien', href: 'https://github.com/Rezillien' }
];

export const extraPages: readonly { path: '/'; name: string; blurb: string }[] = [];
