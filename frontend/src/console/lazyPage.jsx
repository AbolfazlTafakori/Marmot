import { lazy } from 'react';
import { ErrorBox } from './kit';

const loaders = [];
const key = 'marmot.reloaded';
const pause = 30_000;

// After an update the server no longer has the files an open tab was built
// from. One reload fetches the new panel; if that was just tried, say so
// instead of reloading for ever.
function recover(error) {
  const last = Number(sessionStorage.getItem(key)) || 0;
  if (Date.now() - last > pause) {
    sessionStorage.setItem(key, String(Date.now()));
    window.location.reload();
  }
  return { default: () => <ErrorBox e={error} retry={() => window.location.reload()} /> };
}

/** A page or dialog that loads when first shown, or earlier through preloadPages. */
export function lazyPage(from, name) {
  let page;
  const load = () =>
    (page ??= from()
      .then((m) => ({ default: m[name] }))
      .catch(recover));
  loaders.push(load);
  return lazy(load);
}

/** Fetches every page, so that opening one later does not wait for the network. */
export const preloadPages = () => Promise.all(loaders.map((load) => load()));
