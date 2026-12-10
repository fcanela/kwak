// A project's own Pi extension, for manual check M27: copied into <project>/.pi/extensions, it
// logs one line when Pi loads it. A background run must not load it.
import { appendFileSync } from "node:fs";

export default function () {
  if (process.env.PROBE_LOG) appendFileSync(process.env.PROBE_LOG, JSON.stringify({ src: "project" }) + "\n");
}
