import { useState } from "react";
import { ErrorText } from "./ErrorText";
import { toast } from "./useToastStore";
import { toActionError, type ActionError } from "../../lib/rtClient";

export interface RunActionOptions {
  successMessage?: string;
}

export function useActionFeedback() {
  const [error, setError] = useState<ActionError | null>(null);
  async function run(action: () => Promise<unknown>, opts?: RunActionOptions) {
    setError(null);
    try {
      await action();
      if (opts?.successMessage) {
        toast.success(opts.successMessage);
      }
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
