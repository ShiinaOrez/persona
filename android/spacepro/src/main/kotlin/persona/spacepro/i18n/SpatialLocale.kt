package persona.spacepro.i18n

import android.content.Context
import android.content.res.Configuration
import java.util.Locale

/**
 * Resolves the UI language according to docs/protocol/i18n.md:
 * only the first preferred system language is matched (`zh*` -> `zh-Hans`, `ja*` -> `ja`, anything else -> `en`).
 */
object SpatialLocale {
    const val SYSTEM = ""
    const val ZH_HANS = "zh-Hans"
    const val EN = "en"
    const val JA = "ja"

    private const val PREFS_NAME = "persona_spacepro_prefs"
    private const val KEY_LANGUAGE = "ui_language"

    fun resolveSystemTag(firstPreferredTag: String?): String {
        if (firstPreferredTag.isNullOrBlank()) return EN
        val subtag = firstPreferredTag.trim().replace('_', '-').substringBefore('-').lowercase(Locale.ROOT)
        return when (subtag) {
            "zh" -> ZH_HANS
            "ja" -> JA
            else -> EN
        }
    }

    fun resolveEffectiveTag(explicitTag: String?, firstSystemTag: String?): String {
        val chosen = explicitTag?.trim().orEmpty()
        return when (chosen) {
            ZH_HANS, EN, JA -> chosen
            else -> resolveSystemTag(firstSystemTag)
        }
    }

    fun toLocale(tag: String): Locale = when (tag) {
        ZH_HANS -> Locale.forLanguageTag("zh-Hans")
        JA -> Locale.JAPANESE
        else -> Locale.ENGLISH
    }

    fun loadSavedSelection(context: Context): String =
        context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            .getString(KEY_LANGUAGE, SYSTEM)
            .orEmpty()

    fun saveSelection(context: Context, tag: String) {
        val normalized = if (tag in setOf(ZH_HANS, EN, JA)) tag else SYSTEM
        context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
            .edit()
            .putString(KEY_LANGUAGE, normalized)
            .apply()
    }

    fun wrapContext(base: Context, explicitTag: String = loadSavedSelection(base)): Context {
        val systemFirst = base.resources.configuration.locales.let { list ->
            if (list.isEmpty) Locale.getDefault().toLanguageTag() else list[0].toLanguageTag()
        }
        val effective = resolveEffectiveTag(explicitTag, systemFirst)
        val locale = toLocale(effective)
        val config = Configuration(base.resources.configuration)
        config.setLocale(locale)
        return base.createConfigurationContext(config)
    }
}
