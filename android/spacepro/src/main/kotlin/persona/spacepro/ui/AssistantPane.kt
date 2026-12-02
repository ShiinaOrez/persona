package persona.spacepro.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.defaultMinSize
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.runtime.remember
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.design.TextField
import com.pico.spatial.ui.foundation.hover.spatialHoverEffect
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.spacepro.R
import persona.spacepro.state.OptimisticStatus
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.TranscriptRow
import persona.spacepro.state.WorkspaceMode
import persona.spacepro.state.projectTranscriptRows

/**
 * Everyday-first Assistant experience (Super Rule 4):
 * plain language, collapsed-by-default tool execution (Super Rule 2), instant local Processing feedback (Super Rule 5),
 * 1-tap voice/prompt chips (zero virtual-keyboard ambush), and one-tap Demo Mode / Headset Camera QR Pairing.
 */
@Composable
fun AssistantPane(
    state: SpatialUiState,
    onEnterDemo: () -> Unit,
    onScanQr: () -> Unit,
    onOpenManualPairing: () -> Unit,
    onUpdateDraft: (SessionKey, String) -> Unit,
    onSendMessage: (SessionKey, String) -> Unit,
    onToggleToolGroup: (String) -> Unit,
) {
    if (state.workspaceMode == WorkspaceMode.Unpaired) {
        UnpairedWelcomeCard(
            onEnterDemo = onEnterDemo,
            onScanQr = onScanQr,
            onOpenManualPairing = onOpenManualPairing,
        )
        return
    }

    val activeSession = state.activeAssistantSession
    if (activeSession == null) {
        Box(modifier = Modifier.fillMaxSize().padding(32.dp), contentAlignment = Alignment.Center) {
            Text(
                text = stringResource(R.string.spacepro_empty_chat),
                style = spatialBodyStyle(),
                color = PicoTheme.colorScheme.labelSecondary,
            )
        }
        return
    }

    ConversationPane(
        session = activeSession,
        state = state,
        composerPlaceholder = stringResource(R.string.spacepro_composer_placeholder),
        showQuickPromptChips = true,
        onUpdateDraft = onUpdateDraft,
        onSendMessage = onSendMessage,
        onToggleToolGroup = onToggleToolGroup,
    )
}

@Composable
private fun UnpairedWelcomeCard(
    onEnterDemo: () -> Unit,
    onScanQr: () -> Unit,
    onOpenManualPairing: () -> Unit,
) {
    Box(
        modifier = Modifier.fillMaxSize().padding(32.dp),
        contentAlignment = Alignment.Center,
    ) {
        Column(
            modifier = Modifier
                .widthIn(max = 620.dp)
                .clip(RoundedCornerShape(SpatialTokens.WindowRadius))
                .background(SpatialAccents.NeutralSurface)
                .padding(32.dp),
            verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
        ) {
            Text(
                text = stringResource(R.string.spacepro_welcome_title),
                style = spatialTitleStyle(),
                color = PicoTheme.colorScheme.labelPrimary,
            )
            Text(
                text = stringResource(R.string.spacepro_welcome_subtitle),
                style = spatialBodyStyle(),
                color = PicoTheme.colorScheme.labelSecondary,
            )
            Spacer(modifier = Modifier.height(4.dp))
            Row(horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin)) {
                // Single primary filled CTA for the welcome panel (CE-010/CE-014)
                Button(
                    onClick = onEnterDemo,
                    size = ButtonDefaults.Regular,
                    modifier = Modifier.spatialHitTarget(),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = PicoTheme.colorScheme.fillPrimary,
                        contentColor = PicoTheme.colorScheme.labelPrimaryLight,
                    ),
                ) {
                    Text(text = stringResource(R.string.spacepro_try_demo), style = spatialBodyStyle(), maxLines = 1)
                }
                Button(
                    onClick = onScanQr,
                    size = ButtonDefaults.Regular,
                    modifier = Modifier.spatialHitTarget(),
                    leadingIcon = { SpatialLeadingIcon(R.drawable.ic_spacepro_qr) },
                ) {
                    Text(text = stringResource(R.string.spacepro_scan_qr_button), style = spatialBodyStyle(), maxLines = 1)
                }
            }
            Button(
                onClick = onOpenManualPairing,
                size = ButtonDefaults.Regular,
                modifier = Modifier.spatialHitTarget(),
                colors = ButtonDefaults.buttonColors(
                    containerColor = PicoTheme.colorScheme.fillSecondary,
                    contentColor = PicoTheme.colorScheme.labelPrimary,
                ),
            ) {
                Text(text = stringResource(R.string.spacepro_connect_link_button), style = spatialBodyStyle(), maxLines = 1)
            }
        }
    }
}

@Composable
fun ConversationPane(
    session: Session,
    state: SpatialUiState,
    composerPlaceholder: String,
    showQuickPromptChips: Boolean = false,
    onUpdateDraft: (SessionKey, String) -> Unit,
    onSendMessage: (SessionKey, String) -> Unit,
    onToggleToolGroup: (String) -> Unit,
) {
    val rawItems = state.itemsBySession[session.key].orEmpty()
    val optimistic = state.optimisticMessages[session.key].orEmpty()
    val rows = remember(rawItems, optimistic) { projectTranscriptRows(rawItems, optimistic) }
    val draft = state.drafts[session.key].orEmpty()
    val statusPrompt = stringResource(R.string.spacepro_voice_prompt_status)
    val summaryPrompt = stringResource(R.string.spacepro_voice_prompt_summary)

    Column(
        modifier = Modifier
            .fillMaxSize()
            .padding(start = 24.dp, end = 24.dp, bottom = 24.dp),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        if (rows.isEmpty()) {
            Box(
                modifier = Modifier.weight(1f).fillMaxWidth(),
                contentAlignment = Alignment.Center,
            ) {
                Text(
                    text = stringResource(R.string.spacepro_empty_chat),
                    style = spatialBodyStyle(),
                    color = PicoTheme.colorScheme.labelSecondary,
                )
            }
        } else {
            LazyColumn(
                modifier = Modifier.weight(1f).fillMaxWidth(),
                verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
            ) {
                items(rows, key = { it.stableId }) { row ->
                    when (row) {
                        is TranscriptRow.MessageRow -> ChatBubbleRow(row)
                        is TranscriptRow.ToolGroupRow -> CollapsedToolsRow(
                            row = row,
                            expanded = row.stableId in state.expandedToolGroups,
                            onToggle = { onToggleToolGroup(row.stableId) },
                        )
                    }
                }
            }
        }

        if (showQuickPromptChips) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                Button(
                    onClick = { onSendMessage(session.key, statusPrompt) },
                    size = ButtonDefaults.Regular,
                    modifier = Modifier.spatialHitTarget(),
                ) {
                    Text(text = statusPrompt, style = spatialMetaStyle(), maxLines = 1)
                }
                Button(
                    onClick = { onSendMessage(session.key, summaryPrompt) },
                    size = ButtonDefaults.Regular,
                    modifier = Modifier.spatialHitTarget(),
                ) {
                    Text(text = summaryPrompt, style = spatialMetaStyle(), maxLines = 1)
                }
            }
        }

        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
        ) {
            TextField(
                value = draft,
                onValueChange = { onUpdateDraft(session.key, it) },
                modifier = Modifier.weight(1f).defaultMinSize(minHeight = SpatialTokens.HitMin),
                placeholder = { Text(text = composerPlaceholder, style = spatialBodyStyle()) },
                singleLine = true,
            )
            // Single primary filled CTA for the conversation composer (CE-010/CE-014)
            Button(
                onClick = { onSendMessage(session.key, draft) },
                enabled = draft.isNotBlank(),
                size = ButtonDefaults.Regular,
                modifier = Modifier.spatialHitTarget(),
                colors = ButtonDefaults.buttonColors(
                    containerColor = PicoTheme.colorScheme.fillPrimary,
                    contentColor = PicoTheme.colorScheme.labelPrimaryLight,
                ),
                leadingIcon = { SpatialLeadingIcon(R.drawable.ic_spacepro_send) },
            ) {
                Text(text = stringResource(R.string.spacepro_send), style = spatialBodyStyle(), maxLines = 1)
            }
        }
    }
}

@Composable
private fun ChatBubbleRow(row: TranscriptRow.MessageRow) {
    val alignment = if (row.isUser) Alignment.End else Alignment.Start
    val surfaceColor = if (row.isUser) SpatialAccents.UserBubbleSurface else SpatialAccents.NeutralSurface

    Column(
        modifier = Modifier.fillMaxWidth(),
        horizontalAlignment = alignment,
    ) {
        Column(
            modifier = Modifier
                .widthIn(max = 680.dp)
                .clip(RoundedCornerShape(SpatialTokens.CardRadius))
                .background(surfaceColor)
                .padding(horizontal = 18.dp, vertical = 14.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                text = row.text,
                style = spatialBodyStyle(),
                color = PicoTheme.colorScheme.labelPrimary,
            )
            row.optimisticStatus?.let { status ->
                val statusRes = when (status) {
                    OptimisticStatus.Processing -> R.string.spacepro_processing
                    OptimisticStatus.Held -> R.string.spacepro_held
                    OptimisticStatus.Delivered -> R.string.spacepro_delivered
                    OptimisticStatus.Failed -> R.string.spacepro_failed_to_send
                }
                val statusColor = when (status) {
                    OptimisticStatus.Processing -> SpatialAccents.AttentionAmber
                    OptimisticStatus.Held -> SpatialAccents.UnreadBlue
                    OptimisticStatus.Delivered -> PicoTheme.colorScheme.labelTertiary
                    OptimisticStatus.Failed -> SpatialAccents.DangerRed
                }
                Text(
                    text = stringResource(statusRes),
                    style = spatialMetaStyle(),
                    color = statusColor,
                )
            }
        }
    }
}

/** Super Rule 2: collapsed by default into one expandable summary line; manual inspection always available. */
@Composable
private fun CollapsedToolsRow(
    row: TranscriptRow.ToolGroupRow,
    expanded: Boolean,
    onToggle: () -> Unit,
) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .defaultMinSize(minHeight = SpatialTokens.HitMin)
            .clip(RoundedCornerShape(SpatialTokens.CardRadius))
            .background(PicoTheme.colorScheme.fillTertiary)
            .spatialHoverEffect()
            .clickable(onClick = onToggle)
            .padding(horizontal = 18.dp, vertical = 14.dp),
        verticalArrangement = Arrangement.spacedBy(10.dp),
    ) {
        val label = if (expanded) {
            stringResource(R.string.spacepro_tools_summary_expanded, row.steps.size)
        } else {
            stringResource(R.string.spacepro_tools_summary_collapsed, row.steps.size)
        }
        Text(
            text = label,
            style = spatialBodyStyle(),
            color = PicoTheme.colorScheme.labelSecondary,
        )
        if (expanded) {
            row.steps.forEach { step ->
                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Text(
                        text = step.name,
                        style = spatialMetaStyle(),
                        color = if (step.isError) SpatialAccents.DangerRed else PicoTheme.colorScheme.labelPrimary,
                    )
                    if (step.detail.isNotBlank()) {
                        Text(
                            text = step.detail,
                            style = spatialMetaStyle(),
                            color = PicoTheme.colorScheme.labelSecondary,
                        )
                    }
                }
            }
        }
    }
}
