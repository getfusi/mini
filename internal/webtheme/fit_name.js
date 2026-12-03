// @ts-check

const SIZES = [72, 56, 44];

/**
 * Steps the name down until it fits on one line; only a word too long even at the smallest size wraps.
 * @param {HTMLElement} name
 */
function fit(name) {
  name.classList.remove("is-wrapped");
  for (const size of SIZES) {
    name.style.fontSize = `${size}px`;
    if (name.scrollWidth <= name.clientWidth) return;
  }
  name.classList.add("is-wrapped");
}

/**
 * The returned function stops the resize refits.
 * @param {HTMLElement} name
 * @returns {() => void}
 */
export function keepNameFitted(name) {
  const refit = () => fit(name);
  refit();
  void document.fonts.ready.then(() => name.isConnected && refit());
  window.addEventListener("resize", refit);
  return () => window.removeEventListener("resize", refit);
}
