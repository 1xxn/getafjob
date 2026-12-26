// What this build of the extension belongs to; go run ./internal/device/extension writes the address of a site here and into the
// manifest.
export const SITE = '';
// Pages with application forms. The extension opens and reads no others by itself.
export const FORMS = ['https://*.greenhouse.io/*', 'https://*.ashbyhq.com/*'];

// Sites that may be asked for; only one on this computer does without encryption.
export function siteOrigin(text) {
  const u = new URL(text.includes('://') ? text : `https://${text}`);
  if (u.protocol !== 'https:' && !['localhost', '127.0.0.1'].includes(u.hostname)) throw new Error('https');
  return u.origin;
}

export const sitePattern = (origin) => `${new URL(origin).protocol}//${new URL(origin).hostname}/*`;
export const wanted = (origin) => [sitePattern(origin), ...FORMS];
