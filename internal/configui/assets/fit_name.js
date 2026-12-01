export const NAME_SIZES = [72, 56, 44];

// Steps the name down until it fits on one line; only a word too long even at the smallest size wraps.
export function fitName(heading) {
  heading.classList.remove("is-wrapped");
  for (const size of NAME_SIZES) {
    heading.style.fontSize = `${size}px`;
    if (heading.scrollWidth <= heading.clientWidth) return;
  }
  heading.classList.add("is-wrapped");
}
