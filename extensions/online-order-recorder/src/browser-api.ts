// Cross-browser accessor for Chrome MV3 (`chrome`) and Firefox (`browser`) WebExtension APIs.

interface WebExtensionGlobals {
  browser?: ExtensionApi;
  chrome?: ExtensionApi;
}

export function getExtensionApi(): ExtensionApi {
  const globals = globalThis as unknown as WebExtensionGlobals;
  const api = globals.browser ?? globals.chrome;
  if (!api) {
    throw new Error('WebExtension API unavailable (neither browser nor chrome global is defined)');
  }
  return api;
}

export function getActionApi(): ExtensionAction {
  const api = getExtensionApi();
  const actionApi = api.action ?? api.browserAction;
  if (!actionApi) {
    throw new Error('WebExtension action API unavailable');
  }
  return actionApi;
}

export function getSessionStorage(): ExtensionStorageArea {
  const api = getExtensionApi();
  return api.storage.session ?? api.storage.local;
}
