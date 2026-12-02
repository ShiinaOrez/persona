package persona.spacepro.ui

import androidx.annotation.DrawableRes
import androidx.annotation.StringRes
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.pico.spatial.ui.design.Icon
import com.pico.spatial.ui.design.PicoTheme
import persona.core.contracts.AgentState
import persona.spacepro.R

/**
 * Calm visionOS -> PICO OS 6 spatial ergonomics tokens shared across every `:spacepro` container.
 * - Hit targets >= 60 dp for eye-gaze + pinch comfort at ~1.75 m.
 * - Adjacent interactive spacing >= 16 dp; Approve vs Deny / destructive separation >= 24 dp.
 * - Concentric radii: outer WindowRadius (28 dp) - CardInset (12 dp) = CardRadius (16 dp).
 * - Calm micro-OLED typography: >= 17 sp Medium+ body, >= 14 sp Medium metadata.
 */
object SpatialTokens {
    val HitMin = 60.dp
    val GapMin = 16.dp
    val DestructiveGap = 24.dp
    val WindowRadius = 28.dp
    val CardInset = 12.dp
    val CardRadius = 16.dp
    val ControlRadius = 14.dp
    val BodyFontSize = 17.sp
    val MetaFontSize = 14.sp
    val SubTitleFontSize = 18.sp
    val TitleFontSize = 22.sp
}

fun Modifier.spatialHitTarget(): Modifier =
    defaultMinSize(minWidth = SpatialTokens.HitMin, minHeight = SpatialTokens.HitMin)

fun Modifier.spatialIconTarget(): Modifier =
    size(SpatialTokens.HitMin)

@Composable
fun SpatialLeadingIcon(@DrawableRes drawableRes: Int, contentDescription: String? = null) {
    Icon(
        painter = painterResource(drawableRes),
        contentDescription = contentDescription,
        modifier = Modifier.size(20.dp),
    )
}

@Composable
fun spatialBodyStyle(): TextStyle = PicoTheme.typography.bodyLargeMultiline.copy(
    fontSize = SpatialTokens.BodyFontSize,
    fontWeight = FontWeight.Medium,
    lineHeight = 25.sp,
)

@Composable
fun spatialMetaStyle(): TextStyle = PicoTheme.typography.labelMedium.copy(
    fontSize = SpatialTokens.MetaFontSize,
    fontWeight = FontWeight.Medium,
)

@Composable
fun spatialSubtitleStyle(): TextStyle = PicoTheme.typography.titleMedium.copy(
    fontSize = SpatialTokens.SubTitleFontSize,
    fontWeight = FontWeight.SemiBold,
)

@Composable
fun spatialTitleStyle(): TextStyle = PicoTheme.typography.titleLarge.copy(
    fontSize = SpatialTokens.TitleFontSize,
    fontWeight = FontWeight.SemiBold,
)

/**
 * Semantic accent tokens layered cleanly onto PICO OS 6 Cloud Crystal (`PicoTheme`).
 * Approvals and Needs You use calm amber attention accents rather than error red (CE-005 / Persona color hierarchy).
 */
object SpatialAccents {
    val AttentionAmber = Color(0xFFF59E0B)
    val AttentionAmberContainer = Color(0x33F59E0B)
    val WorkingGreen = Color(0xFF34D399)
    val WorkingGreenContainer = Color(0x2E34D399)
    val UnreadBlue = Color(0xFF60A5FA)
    val UnreadBlueContainer = Color(0x2E60A5FA)
    val NeutralSurface = Color(0x1EFFFFFF)
    val UserBubbleSurface = Color(0x383B82F6)
    val TerminalSurface = Color(0xD9090D16)
    val TerminalText = Color(0xFFE2E8F0)
    val TerminalPrompt = Color(0xFF38BDF8)
    val DangerRed = Color(0xFFEF4444)
    val DangerContainer = Color(0x33EF4444)
}

@Composable
fun agentStateColor(state: AgentState): Color = when (state) {
    AgentState.NeedsYou -> SpatialAccents.AttentionAmber
    AgentState.Working -> SpatialAccents.WorkingGreen
    AgentState.Unread -> SpatialAccents.UnreadBlue
    AgentState.Idle -> PicoTheme.colorScheme.labelTertiary
    AgentState.Offline -> PicoTheme.colorScheme.labelQuaternary
    AgentState.Unknown -> PicoTheme.colorScheme.labelQuaternary
}

@StringRes
fun agentStateLabelRes(state: AgentState): Int = when (state) {
    AgentState.NeedsYou -> R.string.spacepro_state_needs_you
    AgentState.Working -> R.string.spacepro_state_working
    AgentState.Unread -> R.string.spacepro_state_unread
    AgentState.Idle -> R.string.spacepro_state_seen
    AgentState.Offline -> R.string.spacepro_state_offline
    AgentState.Unknown -> R.string.spacepro_state_unknown
}

@Composable
fun interactionKindLabel(kind: String): String = stringResource(
    when (kind) {
        "permission" -> R.string.spacepro_request_kind_permission
        "plan" -> R.string.spacepro_request_kind_plan
        "question" -> R.string.spacepro_request_kind_question
        "screen" -> R.string.spacepro_request_kind_screen
        else -> R.string.spacepro_request_kind_other
    },
)
