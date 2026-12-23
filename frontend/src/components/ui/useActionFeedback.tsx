import { useState } from "react";
import { ErrorText } from "./ErrorText";
import { toActionError, type ActionError } from "../../lib/rtClient";

export function useActionFeedback() {
  const [error, setError] = useState<ActionError | null>(null);
  async function run(action: () => Promise<unknown>) {
    setError(null);
    try {
      await action();
      return true;
    } catch (err) {
      setError(toActionError(err));
      return false;
    }
  }
  return {
    run,
    feedback: error ? <ErrorText error={error} onDismiss={() => setError(null)} /> : null,
  };
}
