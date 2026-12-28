import { useActionFeedback } from "../../components/ui/useActionFeedback";
import React, { useMemo, useState } from "react";
import {
  AlertTriangle,
  CheckCircle2,
  FolderOpen,
  KeyRound,
  LogIn,
  LogOut,
  Plug,
  PlugZap,
  RefreshCw,
  RotateCcw,
  Save,
  Search,
  XCircle,
} from "lucide-react";
import {
  type AgentAuthState,
  type AgentConnectionState,
  type AgentProviderInfo,
} from "../../contracts/generated";
import { Badge } from "../../components/ui/Badge";
import { Button } from "../../components/ui/Button";
import { Dialog } from "../../components/ui/Dialog";
import { getBridge, isDesktop } from "../../lib/bridge";
import { translateServerMessage, useT, type MessageKey } from "../../lib/i18n";
import { useProvidersStore } from "../providers/useProvidersStore";
import { LoginPromptDialog } from "./LoginPromptDialog";
import { useAgentStore } from "./useAgentStore";

function statusMeta(state: AgentConnectionState, t: (k: MessageKey) => string) {
  switch (state) {
    case "connected":
      return {
        labelClass: "",
        icon: <CheckCircle2 size={13} className="status-icon--ok" />,
        label: t("agent.status.connected"),
      };
    case "connecting":
      return {
        labelClass: "",
        icon: <RefreshCw size={13} className="animate-spin status-icon--warn" />,
        label: t("agent.status.connecting"),
      };
    case "unauthenticated":
      return {
        labelClass: "",
        icon: <AlertTriangle size={13} className="status-icon--warn" />,
        label: t("agent.status.unauthenticated"),
      };
    case "missing":
      return {
        labelClass: "",
        icon: <Search size={13} className="status-icon--warn" />,
        label: t("agent.status.missing"),
      };
    case "error":
      return {
        labelClass: "agent-provider-status--error",
        icon: <XCircle size={13} className="status-icon--error" />,
        label: t("agent.status.error"),
      };
    case "disconnected":
    default:
      return {
        labelClass: "",
        icon: <Plug size={13} className="status-icon--muted" />,
        label: t("agent.status.disconnected"),
      };
  }
}

function authLabel(
  auth: AgentAuthState,
  accountInfo: string,
  t: (k: MessageKey) => string
): string {
  switch (auth) {
    case "authenticated":
      return accountInfo || t("agent.connections.authAuthenticated");
    case "unauthenticated":
      return t("agent.connections.authUnauthenticated");
    case "unsupported":
      return t("agent.connections.authUnsupported");
    case "unknown":
    default:
      return t("agent.connections.authUnknown");
  }
}

export interface AgentProviderCardProps {
  provider: AgentProviderInfo;
  disabled?: boolean;
}

interface ModelPickerProps {
  provider: AgentProviderInfo;
  disabled: boolean;
  onChange: (model: string, effort: string) => void;
}

/**
 * A model's name/description. Models the CLI cannot enumerate itself (aliases such as "opus") come from the
 * registry without text, so the UI supplies it in the user's language; models the CLI lists keep its own text.
 */
function modelText(
  t: ReturnType<typeof useT>,
  model: { id: string; name: string; description?: string } | undefined,
  field: "name" | "description"
): string {
  if (!model) return "";
  const key = `agent.model.alias.${model.id}.${field}`;
  return (
    translateServerMessage(t, key, undefined) ??
    (field === "name" ? model.name : (model.description ?? ""))
  );
}

// ModelPicker lists exactly the models the provider's CLI reports (never a hardcoded list).
const ModelPicker: React.FC<ModelPickerProps> = ({ provider, disabled, onChange }) => {
  const t = useT();
  const models = provider.models ?? [];
  const selected = models.find((m) => m.id === provider.selected_model);
  const efforts = selected?.efforts ?? [];
  const currentModel = models.find((m) => m.id === provider.current_model);
  const currentName = currentModel && modelText(t, currentModel, "name");

  if (models.length === 0) {
    return (
      <div className="agent-model-row">
        <span className="agent-provider-meta__label">{t("agent.model.label")}:</span>
        <span className="agent-model-row__hint">
          {provider.id === "antigravity"
            ? t("agent.model.connectToLoad")
            : t("agent.model.unavailable")}
        </span>
      </div>
    );
  }

  return (
    <div className="agent-model-row">
      <label className="agent-provider-meta__label" htmlFor={`agent-model-${provider.id}`}>
        {t("agent.model.label")}:
      </label>
      <select
        id={`agent-model-${provider.id}`}
        className="input-control agent-model-row__select"
        value={provider.selected_model}
        onChange={(e) => onChange(e.target.value, "")}
        disabled={disabled}
        title={modelText(t, selected, "description")}
      >
        <option value="">{t("agent.model.providerDefault")}</option>
        {models.map((m) => (
          <option key={m.id} value={m.id} title={modelText(t, m, "description") || m.id}>
            {modelText(t, m, "name")}
          </option>
        ))}
      </select>
      {efforts.length > 0 && (
        <select
          aria-label={t("agent.model.effort")}
          className="input-control agent-model-row__select agent-model-row__select--effort"
          value={provider.selected_effort}
          onChange={(e) => onChange(provider.selected_model, e.target.value)}
          disabled={disabled}
        >
          <option value="">
            {t("agent.model.effortDefault")}
            {selected?.default_effort ? ` (${selected.default_effort})` : ""}
          </option>
          {efforts.map((e) => (
            <option key={e} value={e}>
              {e}
            </option>
          ))}
        </select>
      )}
      {provider.active && currentName && (
        <span className="agent-model-row__hint">
          {t("agent.model.running")}: {currentName}
        </span>
      )}
    </div>
  );
};

export const AgentProviderCard: React.FC<AgentProviderCardProps> = ({
  provider,
  disabled = false,
}) => {
  const t = useT();
  const probeProvider = useAgentStore((s) => s.probeProvider);
  const setCustomPath = useAgentStore((s) => s.setCustomPath);
  const setModel = useAgentStore((s) => s.setModel);
  const loginProvider = useAgentStore((s) => s.loginProvider);
  const logoutProvider = useAgentStore((s) => s.logoutProvider);
  const connectProvider = useAgentStore((s) => s.connectProvider);
  const disconnect = useAgentStore((s) => s.disconnect);
  const busyAction = useAgentStore((s) => s.busyAction);
  const loginPrompt = useAgentStore((s) => s.loginPrompts[provider.id]);
  const providerLink = useAgentStore((s) => s.providerLinks[provider.id]);
  const linkProvider = useAgentStore((s) => s.linkProvider);
  const unlinkProvider = useAgentStore((s) => s.unlinkProvider);

  const rawBuiltins = useProvidersStore((s) => s.data?.builtins);
  const builtins = useMemo(() => rawBuiltins ?? [], [rawBuiltins]);

  const linkedCredKey = providerLink
    ? `${providerLink.provider_id}:${providerLink.credential_id}`
    : "";

  const compatibleCreds = useMemo(() => {
    if (!provider.compatible_providers || provider.compatible_providers.length === 0) {
      return [];
    }
    const result: Array<{
      credentialId: string;
      providerId: string;
      providerName: string;
      credentialName: string;
    }> = [];

    for (const b of builtins) {
      if (provider.compatible_providers.includes(b.id)) {
        for (const c of b.credentials ?? []) {
          result.push({
            credentialId: c.id,
            providerId: b.id,
            providerName: b.display_name,
            credentialName: c.name,
          });
        }
      }
    }
    return result;
  }, [builtins, provider.compatible_providers]);

  const activeBillingSource = useMemo(() => {
    if (!linkedCredKey) {
      return provider.auth_mode === "api_key"
        ? t("agent.connections.authModeApiKey")
        : t("agent.connections.oauthDefault");
    }
    const found = compatibleCreds.find(
      (c) => `${c.providerId}:${c.credentialId}` === linkedCredKey
    );
    return found
      ? t("agent.connections.linkedApiKeyOption", {
          provider: found.providerName,
          credential: found.credentialName,
        })
      : t("agent.connections.oauthDefault");
  }, [linkedCredKey, compatibleCreds, provider.auth_mode, t]);

  const handleSelectLinkedCred = (val: string) => {
    const [targetProviderId, credId] = val.split(":");
    if (targetProviderId && credId) {
      void linkProvider(provider.id, targetProviderId, credId).catch(() => {});
    } else {
      void unlinkProvider(provider.id).catch(() => {});
    }
  };

  const [probing, setProbing] = useState(false);
  const [customDraft, setCustomDraft] = useState<string | null>(null);
  const [showKeyForm, setShowKeyForm] = useState(false);
  const [apiKeyDraft, setApiKeyDraft] = useState("");
  const [confirmSystemLogout, setConfirmSystemLogout] = useState(false);

  const customInput = customDraft ?? (provider.custom_path || "");
  const isDirty = customDraft !== null && customDraft !== (provider.custom_path || "");
  const badge = provider.installing
    ? {
        labelClass: "",
        icon: <RefreshCw size={13} className="animate-spin status-icon--warn" />,
        label: t("agent.status.installing", { percent: Math.round(provider.install_percent) }),
      }
    : statusMeta(provider.state, t);
  const canConnect =
    provider.supported && provider.state !== "missing" && Boolean(provider.resolved_path);

  const handleProbe = async () => {
    setProbing(true);
    try {
      await probeProvider(provider.id);
    } finally {
      setProbing(false);
    }
  };

  const { run: runAction, feedback } = useActionFeedback();
  const handleSavePath = async () => {
    setProbing(true);
    try {
      if (!(await runAction(() => setCustomPath(provider.id, customInput.trim())))) return;
      setCustomDraft(null);
    } finally {
      setProbing(false);
    }
  };

  const handleResetPath = async () => {
    setCustomDraft(null);
    setProbing(true);
    try {
      if (!(await runAction(() => setCustomPath(provider.id, "")))) return;
    } finally {
      setProbing(false);
    }
  };

  const handleBrowse = async () => {
    const bridge = getBridge();
    if (!bridge?.BrowseExecutable) return;
    try {
      const selected = await bridge.BrowseExecutable(
        t("agent.connections.browseTitle", { name: provider.name })
      );
      if (selected) {
        setCustomDraft(selected);
      }
    } catch (err) {
      console.error("Browse agent executable failed:", err);
    }
  };

  const handleKeyLogin = async () => {
    await loginProvider(provider.id, apiKeyDraft.trim());
    setApiKeyDraft("");
    setShowKeyForm(false);
  };

  const handleSignOutClick = () => {
    if (linkedCredKey) {
      void unlinkProvider(provider.id).catch(() => {});
      return;
    }
    // Subscription sign-out invokes the system CLI logout (1:1 with the host machine),
    // so require explicit confirmation before signing out the user's host CLI session.
    if (provider.auth_mode !== "api_key") {
      setConfirmSystemLogout(true);
      return;
    }
    void logoutProvider(provider.id);
  };

  const handleConfirmSystemLogout = async () => {
    setConfirmSystemLogout(false);
    await logoutProvider(provider.id);
  };

  return (
    <div className={`agent-provider-card${provider.active ? " agent-provider-card--active" : ""}`}>
      {feedback}
      <div className="agent-provider-card__top">
        <div className="agent-provider-card__identity">
          <div className="agent-provider-card__title-row">
            <span className="agent-provider-card__name">{provider.name}</span>
            <Badge>{provider.executable}</Badge>
          </div>
        </div>

        <span className="agent-provider-card__status">
          {badge.icon}
          <span className={badge.labelClass}>
            {provider.supported ? badge.label : t("agent.connections.authUnsupported")}
          </span>
        </span>
      </div>

      {!provider.supported && provider.unsupported_reason && (
        <div className="agent-provider-note">{provider.unsupported_reason}</div>
      )}

      <div className="agent-provider-summary">
        <span>{provider.version || "—"}</span>
        <span aria-hidden="true">·</span>
        <span title={provider.account_info || ""}>
          {authLabel(provider.auth_state, provider.account_info, t)}
        </span>
      </div>

      {provider.supported && provider.state !== "missing" && (
        <ModelPicker
          provider={provider}
          disabled={disabled || probing || busyAction || provider.busy}
          onChange={(model, effort) => void setModel(provider.id, model, effort)}
        />
      )}

      {provider.supported && provider.state !== "missing" && compatibleCreds.length > 0 && (
        <div className="agent-model-row">
          <label
            className="agent-provider-meta__label"
            htmlFor={`agent-credential-link-${provider.id}`}
          >
            {t("agent.connections.linkedCredential")}:
          </label>
          <select
            id={`agent-credential-link-${provider.id}`}
            className="input-control agent-model-row__select"
            value={linkedCredKey}
            onChange={(e) => handleSelectLinkedCred(e.target.value)}
            disabled={disabled || probing || busyAction}
            aria-label={t("agent.connections.linkedCredAriaLabel")}
          >
            <option value="">{t("agent.connections.oauthDefault")}</option>
            {compatibleCreds.map((c) => (
              <option
                key={`${c.providerId}:${c.credentialId}`}
                value={`${c.providerId}:${c.credentialId}`}
              >
                {t("agent.connections.linkedApiKeyOption", {
                  provider: c.providerName,
                  credential: c.credentialName,
                })}
              </option>
            ))}
          </select>
        </div>
      )}

      {provider.active && (
        <div className="agent-active-billing">
          <span className="agent-active-billing__label">
            {t("agent.connections.activeSource")}:
          </span>
          <Badge>{activeBillingSource}</Badge>
        </div>
      )}

      {provider.last_error && (
        <div className="agent-provider-error" role="alert">
          {translateServerMessage(t, provider.last_error_key, provider.last_error_params) ??
            provider.last_error}
        </div>
      )}

      {showKeyForm && (
        <div className="input-action-row agent-path-row">
          <input
            type="password"
            className="input-control input-control--mono"
            value={apiKeyDraft}
            onChange={(e) => setApiKeyDraft(e.target.value)}
            autoComplete="new-password"
            spellCheck={false}
            placeholder={
              provider.id === "antigravity"
                ? t("agent.connections.geminiApiKeyPlaceholder")
                : t("agent.connections.apiKeyPlaceholder")
            }
            disabled={disabled || probing || busyAction}
          />
          <Button
            variant="primary"
            size="sm"
            onClick={() => void handleKeyLogin()}
            disabled={disabled || probing || busyAction || !apiKeyDraft.trim()}
          >
            {t("agent.connections.apiKeySubmit")}
          </Button>
        </div>
      )}

      <div className="agent-provider-card__actions">
        {provider.supported && provider.resolved_path && (
          <>
            {provider.auth_state === "authenticated" ? (
              <Button size="sm" onClick={handleSignOutClick} disabled={disabled || busyAction}>
                <LogOut size={12} />
                {t("agent.connections.signOut")}
              </Button>
            ) : (
              <>
                <Button
                  size="sm"
                  onClick={() => setShowKeyForm((v) => !v)}
                  disabled={disabled || busyAction}
                >
                  <KeyRound size={12} />
                  {t("agent.connections.apiKeyToggle")}
                </Button>
                <Button
                  size="sm"
                  onClick={() => void loginProvider(provider.id)}
                  disabled={disabled || busyAction}
                >
                  <LogIn size={12} />
                  {t("agent.connections.signIn")}
                </Button>
              </>
            )}
          </>
        )}

        {provider.active ? (
          <Button size="sm" onClick={() => void disconnect()} disabled={disabled || busyAction}>
            <Plug size={12} />
            {t("agent.connections.disconnect")}
          </Button>
        ) : (
          <Button
            variant="primary"
            size="sm"
            onClick={() => void connectProvider(provider.id)}
            disabled={disabled || !canConnect || busyAction || provider.state === "connecting"}
          >
            <PlugZap size={12} />
            {t("agent.connections.connect")}
          </Button>
        )}
      </div>

      <details className="form-disclosure">
        <summary className="form-disclosure__summary">{t("agent.connections.details")}</summary>
        <div className="form-disclosure__content">
          <div className="agent-provider-meta">
            <span className="agent-provider-meta__label">{t("agent.connections.version")}:</span>
            <span className="agent-provider-meta__val">{provider.version || "—"}</span>

            <span className="agent-provider-meta__label">{t("agent.connections.auth")}:</span>
            <span className="agent-provider-meta__val" title={provider.account_info || ""}>
              {authLabel(provider.auth_state, provider.account_info, t)}
            </span>

            <span className="agent-provider-meta__label">{t("agent.connections.location")}:</span>
            <span
              className="agent-provider-meta__val"
              title={provider.resolved_path || t("agent.source.none")}
            >
              {provider.resolved_path || t("agent.source.none")}
            </span>

            {provider.source !== "none" && (
              <>
                <span className="agent-provider-meta__label">{t("agent.connections.source")}:</span>
                <span className="agent-provider-meta__val">
                  {t(`agent.source.${provider.source}`)}
                </span>
              </>
            )}

            {provider.isolated_profile_dir && (
              <>
                <span className="agent-provider-meta__label">
                  {t("agent.connections.profileDir")}:
                </span>
                <span className="agent-provider-meta__val" title={provider.isolated_profile_dir}>
                  {provider.isolated_profile_dir}
                </span>
              </>
            )}

            {provider.protocol_version > 0 && (
              <>
                <span className="agent-provider-meta__label">
                  {t("agent.connections.protocol")}:
                </span>
                <span className="agent-provider-meta__val">
                  ACP v{provider.protocol_version}
                  {provider.agent_name ? ` (${provider.agent_name})` : ""}
                </span>
              </>
            )}

            <span className="agent-provider-meta__label">{t("agent.connections.billing")}:</span>
            <span className="agent-provider-meta__val agent-provider-meta__val--strong">
              {activeBillingSource}
            </span>
          </div>

          {provider.supported && provider.auth_state !== "authenticated" && (
            <p className="agent-provider-note">{t(`agent.provider.${provider.id}.signInHint`)}</p>
          )}

          <div className="input-action-row agent-path-row">
            <input
              type="text"
              className="input-control input-control--mono"
              value={customInput}
              onChange={(e) => setCustomDraft(e.target.value)}
              placeholder={t("agent.connections.pathPlaceholder")}
              disabled={disabled || probing || busyAction}
            />
            {isDesktop() && (
              <Button
                size="sm"
                onClick={() => void handleBrowse()}
                disabled={disabled || probing || busyAction}
                title={t("agent.connections.browse")}
              >
                <FolderOpen size={12} />
                {t("agent.connections.browse")}
              </Button>
            )}
            {isDirty && (
              <Button
                variant="primary"
                size="sm"
                onClick={() => void handleSavePath()}
                disabled={disabled || probing || busyAction}
              >
                <Save size={12} />
                {t("agent.connections.savePath")}
              </Button>
            )}
            {Boolean(provider.custom_path) && !isDirty && (
              <Button
                size="sm"
                onClick={() => void handleResetPath()}
                disabled={disabled || probing || busyAction}
              >
                <RotateCcw size={12} />
                {t("agent.connections.clearPath")}
              </Button>
            )}
          </div>

          <div className="agent-provider-card__actions">
            <Button
              size="sm"
              onClick={() => void handleProbe()}
              disabled={disabled || probing || busyAction}
            >
              <RefreshCw size={12} className={probing ? "animate-spin" : ""} />
              {t("agent.connections.probe")}
            </Button>
          </div>
        </div>
      </details>
      {loginPrompt && <LoginPromptDialog provider={provider} prompt={loginPrompt} />}
      {confirmSystemLogout && (
        <Dialog
          title={t("agent.logoutConfirm.title", { name: provider.name })}
          size="sm"
          onClose={() => setConfirmSystemLogout(false)}
          footer={
            <>
              <Button type="button" onClick={() => setConfirmSystemLogout(false)}>
                {t("agent.login.cancel")}
              </Button>
              <Button
                type="button"
                variant="primary"
                onClick={() => void handleConfirmSystemLogout()}
              >
                {t("agent.logoutConfirm.confirm")}
              </Button>
            </>
          }
        >
          <p>
            {t("agent.logoutConfirm.desc", {
              name: provider.name,
              executable: provider.executable,
            })}
          </p>
        </Dialog>
      )}
    </div>
  );
};
