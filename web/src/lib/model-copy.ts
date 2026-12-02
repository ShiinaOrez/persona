// Localizes well-known English CLI boilerplate model names and descriptions for the model panel and model picker.
// Kept in its own lazy module so FIRST_SCREEN_BUDGET stays untouched.
import { t } from "../i18n";

const DEFAULT_RECOMMENDED_RE = /^default\s*\(recommended\)$/i;
const USE_DEFAULT_CURRENTLY_RE = /^use the default model\s*\(currently\s+([^)]+)\)$/i;
const USE_DEFAULT_RE = /^use the default model$/i;
const CUSTOM_TIER_MODEL_RE = /^custom\s+([A-Za-z0-9._-]+)\s+model\s*\(([^)]+)\)$/i;
const SERVED_THROUGH_GATEWAY_RE = /^served through the\s+(.+?)\s+gateway\.?$/i;
const PRICE_PER_MTOK_RE = /^(\$[0-9.,]+\s*\/\s*\$[0-9.,]+)\s+per\s+mtok$/i;

/** Localizes Claude Code's synthetic "Default (recommended)" name while leaving concrete model names untouched. */
export function localizeModelName(name: string, id?: string): string {
  const trimmed = name.trim();
  if (DEFAULT_RECOMMENDED_RE.test(trimmed) || (id === "default" && trimmed.toLowerCase() === "default (recommended)")) {
    return t("ui-modelpanel.default_recommended");
  }
  return name;
}

function localizeDescriptionPart(part: string): string {
  const s = part.trim();
  if (!s) return "";
  if (USE_DEFAULT_RE.test(s)) return t("ui-modelpanel.desc_use_default");
  const cur = USE_DEFAULT_CURRENTLY_RE.exec(s);
  if (cur) return t("ui-modelpanel.desc_use_default_currently", { model: cur[1].trim() });
  const custom = CUSTOM_TIER_MODEL_RE.exec(s);
  if (custom) return t("ui-modelpanel.desc_custom_tier_model", { tier: custom[1], id: custom[2].trim() });
  const gw = SERVED_THROUGH_GATEWAY_RE.exec(s);
  if (gw) return t("ui-modelpanel.desc_served_through_gateway", { gateway: gw[1].trim() });
  const price = PRICE_PER_MTOK_RE.exec(s);
  if (price) return t("ui-modelpanel.desc_price_per_mtok", { price: price[1].replace(/\s+/g, "") });
  switch (s) {
    case "Best for everyday, complex tasks":
      return t("ui-modelpanel.desc_claude_opus");
    case "Efficient for routine tasks":
      return t("ui-modelpanel.desc_claude_sonnet");
    case "Fastest for quick answers":
      return t("ui-modelpanel.desc_claude_haiku");
    case "Most capable for your hardest and longest-running tasks":
      return t("ui-modelpanel.desc_claude_fable");
    case "Requires usage credits":
      return t("ui-modelpanel.desc_requires_credits");
    default:
      return s;
  }
}

/** Localizes known English CLI boilerplate segments in a model description (" · "-separated), preserving custom text. */
export function localizeModelDescription(description: string | undefined): string | undefined {
  if (!description) return description;
  const parts = description.split(/\s*·\s*/);
  const localized = parts.map(localizeDescriptionPart).filter(Boolean);
  return localized.length ? localized.join(" · ") : description;
}
