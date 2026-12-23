import { it, expect } from "vitest";
import { useAgentStore } from "./useAgentStore";
import { getActiveBillingSource } from "./screenContext";
it("reads current provider links even before credential names load", () => {
  useAgentStore.setState({
    providerLinks: {
      codex: { agent_provider_id: "codex", provider_id: "openai", credential_id: "abc" },
    },
  });
  expect(getActiveBillingSource("codex", ["openai"])).not.toContain("OAuth");
  useAgentStore.setState({ providerLinks: {} });
  expect(getActiveBillingSource("codex", ["openai"])).toContain("OAuth");
});
