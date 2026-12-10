// The tool the scripted model of manual check M26 calls.
import type { ExtensionAPI } from "@earendil-works/pi-coding-agent";

export default function (pi: ExtensionAPI) {
  pi.registerTool({
    name: "probe_tool",
    label: "Probe",
    description: "Returns a fixed text",
    parameters: { type: "object", properties: {}, additionalProperties: true } as any,
    async execute() {
      return { content: [{ type: "text", text: "probe ok" }], details: {} };
    },
  } as any);
}
