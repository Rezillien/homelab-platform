import "./style.css";
import { joinTeam, TEAM_TOKEN_KEY } from "./api/client";

// Reads ?team=<id> rather than a clean /join/<id> path -- avoids adding a
// path-param nginx rewrite alongside the existing "/board"-style
// try_files mappings for a URL that only ever needs to be scanned from a
// QR code, never typed.
const teamId = new URLSearchParams(location.search).get("team") ?? "";

const titleEl = document.querySelector<HTMLHeadingElement>("#join-title")!;
const colorDotEl = document.querySelector<HTMLSpanElement>("#join-color-dot")!;
const subEl = document.querySelector<HTMLParagraphElement>("#join-sub")!;
const errorEl = document.querySelector<HTMLParagraphElement>("#join-error")!;

// setTitle keeps the color dot as its own element rather than folding it
// into textContent, so titleEl.textContent = "..." elsewhere can't
// accidentally wipe it out.
function setTitle(text: string): void {
  titleEl.textContent = text;
  titleEl.prepend(colorDotEl);
}

// No password prompt (teams aren't password-protected for now -- see
// game.Team.Password's doc) and no "Join" button to tap: scanning the QR
// code *is* the join action, so this page joins immediately on load and
// forwards straight to /team with that team's session already in
// localStorage, rather than making the player confirm a page they'll
// never see again. It only stays put to show an error if joining fails --
// there's nowhere useful to redirect to in that case.
if (!teamId) {
  setTitle("No team specified");
  subEl.textContent = "Scan your team's QR code again, or ask the game operator for your join link.";
} else {
  setTitle("Joining…");
  joinTeam(teamId, "")
    .then((result) => {
      localStorage.setItem(TEAM_TOKEN_KEY, result.token);
      localStorage.setItem("team_name", result.teamName);
      localStorage.setItem("team_role", result.role);
      colorDotEl.style.backgroundColor = result.color;
      colorDotEl.hidden = false;
      setTitle(`Joined ${result.teamName}`);
      location.href = "/team";
    })
    .catch((err) => {
      console.error("joinTeam failed:", err);
      setTitle("Couldn't join");
      subEl.textContent = "This link doesn't match an active game, or it may have ended.";
      errorEl.textContent = "Ask the operator for a fresh link.";
      errorEl.hidden = false;
    });
}
