// The service worker: push messages and the page for no connection. Trusted Types want the address of its script from a
// policy, and this one knows a single address.

interface ScriptAddress {
  createScriptURL: (path: string) => string;
}
const types = (window as { trustedTypes?: { createPolicy: (name: string, rules: ScriptAddress) => ScriptAddress } }).trustedTypes;
const policy = types?.createPolicy('worker', { createScriptURL: () => '/sw.js' });

export function registerWorker(): Promise<ServiceWorkerRegistration> {
  return navigator.serviceWorker.register(policy ? policy.createScriptURL('') : '/sw.js', { scope: '/' });
}
