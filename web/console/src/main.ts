// Entry point of the Launchpad console bundle (emitted as app.js).
import { start } from "./app";
import { initTheme } from "./lib/theme";
import { initScrollRegions, initShell } from "./ui/shell";

// First, so the stored theme applies before any screen renders.
initTheme();
initShell();
initScrollRegions();
void start();
