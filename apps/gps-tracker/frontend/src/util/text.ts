// Leaflet treats a string tooltip, popup or divIcon `html` as HTML, so a
// tracker ID or team name containing markup would run in the viewer's page.
// Every label that comes from data goes through textEl instead: an element
// whose textContent is the value, so markup stays literal.
export function textEl(value: string): HTMLElement {
  const el = document.createElement("span");
  el.textContent = value;
  return el;
}
