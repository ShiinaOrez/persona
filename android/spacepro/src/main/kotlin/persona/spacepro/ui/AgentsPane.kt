package persona.spacepro.ui

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.itemsIndexed
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.res.stringResource
import androidx.compose.ui.unit.dp
import com.pico.spatial.ui.design.Button
import com.pico.spatial.ui.design.ButtonDefaults
import com.pico.spatial.ui.design.Chip
import com.pico.spatial.ui.design.PicoTheme
import com.pico.spatial.ui.design.Text
import com.pico.spatial.ui.foundation.hover.spatialHoverEffect
import persona.core.contracts.Machine
import persona.core.contracts.Session
import persona.core.contracts.SessionKey
import persona.spacepro.R
import persona.spacepro.state.AgentQuickFilter
import persona.spacepro.state.SpatialUiState
import persona.spacepro.state.WorkspaceMode

/**
 * Agents workspace (Super Rule 4): designed for people collaborating directly with Claude Code,
 * Codex, Orca, and herdr. Launches live companion Subwindows, detached Agent WindowContainers,
 * and floating spatial Remote Screen windows.
 * Enforces max 1 primary filled CTA per panel (CE-010/CE-014), >=60dp hit targets, and >=16dp gaps.
 */
@Composable
fun AgentsPane(
    state: SpatialUiState,
    onSelectFilter: (AgentQuickFilter) -> Unit,
    onInspectSession: (SessionKey) -> Unit,
    onPopOutSession: (SessionKey) -> Unit,
    onOpenRemoteScreen: (Machine) -> Unit,
    onEnterDemo: () -> Unit,
) {
    if (state.workspaceMode == WorkspaceMode.Unpaired) {
        Box(modifier = Modifier.fillMaxSize().padding(32.dp), contentAlignment = Alignment.Center) {
            Column(
                horizontalAlignment = Alignment.CenterHorizontally,
                verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
            ) {
                Text(
                    text = stringResource(R.string.spacepro_no_agents),
                    style = spatialSubtitleStyle(),
                    color = PicoTheme.colorScheme.labelSecondary,
                )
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
            }
        }
        return
    }

    val machineLookup = state.machines.associateBy { it.id }
    val sessions = state.filteredAgentSessions

    Column(
        modifier = Modifier
            .fillMaxSize()
            .padding(start = 24.dp, end = 24.dp, bottom = 24.dp),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            FilterChipButton(
                label = stringResource(R.string.spacepro_filter_all),
                selected = state.agentFilter == AgentQuickFilter.All,
                onClick = { onSelectFilter(AgentQuickFilter.All) },
            )
            FilterChipButton(
                label = stringResource(R.string.spacepro_filter_needs_you),
                selected = state.agentFilter == AgentQuickFilter.NeedsYou,
                onClick = { onSelectFilter(AgentQuickFilter.NeedsYou) },
            )
            FilterChipButton(
                label = stringResource(R.string.spacepro_filter_working),
                selected = state.agentFilter == AgentQuickFilter.Working,
                onClick = { onSelectFilter(AgentQuickFilter.Working) },
            )
            Spacer(modifier = Modifier.weight(1f))
            Text(
                text = stringResource(R.string.spacepro_sessions_count, sessions.size),
                style = spatialMetaStyle(),
                color = PicoTheme.colorScheme.labelTertiary,
            )
        }

        if (sessions.isEmpty()) {
            Box(modifier = Modifier.weight(1f).fillMaxWidth(), contentAlignment = Alignment.Center) {
                Text(
                    text = stringResource(R.string.spacepro_no_agents),
                    style = spatialBodyStyle(),
                    color = PicoTheme.colorScheme.labelSecondary,
                )
            }
        } else {
            val primaryCardKey = state.selectedAgentSessionKey ?: sessions.firstOrNull()?.key
            LazyColumn(
                modifier = Modifier.weight(1f).fillMaxWidth(),
                verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
            ) {
                itemsIndexed(sessions, key = { _, it -> it.key.path }) { _, session ->
                    val machine = machineLookup[session.machineId]
                    AgentSessionCard(
                        session = session,
                        machine = machine,
                        selected = state.selectedAgentSessionKey == session.key,
                        isPrimaryCta = session.key == primaryCardKey,
                        onInspect = { onInspectSession(session.key) },
                        onPopOut = { onPopOutSession(session.key) },
                        onOpenRemoteScreen = machine?.let { m -> { onOpenRemoteScreen(m) } },
                    )
                }
            }
        }
    }
}

@Composable
private fun FilterChipButton(
    label: String,
    selected: Boolean,
    onClick: () -> Unit,
) {
    Chip(
        label = { Text(text = label, style = spatialBodyStyle(), maxLines = 1) },
        onClick = onClick,
        modifier = Modifier
            .spatialHitTarget()
            .then(
                if (selected) {
                    Modifier.clip(RoundedCornerShape(SpatialTokens.ControlRadius)).background(PicoTheme.colorScheme.fillSecondary)
                } else {
                    Modifier
                },
            ),
    )
}

@Composable
private fun AgentSessionCard(
    session: Session,
    machine: Machine?,
    selected: Boolean,
    isPrimaryCta: Boolean,
    onInspect: () -> Unit,
    onPopOut: () -> Unit,
    onOpenRemoteScreen: (() -> Unit)?,
) {
    val stateColor = agentStateColor(session.foldedState)
    val surfaceColor = if (selected) PicoTheme.colorScheme.fillSecondary else SpatialAccents.NeutralSurface

    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(SpatialTokens.CardRadius))
            .background(surfaceColor)
            .spatialHoverEffect()
            .clickable(onClick = onInspect)
            .padding(20.dp),
        verticalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Box(
                modifier = Modifier
                    .size(12.dp)
                    .clip(CircleShape)
                    .background(stateColor),
            )
            Column(modifier = Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(
                    text = session.displayTitle,
                    style = spatialSubtitleStyle(),
                    color = PicoTheme.colorScheme.labelPrimary,
                    maxLines = 1,
                )
                val subtitle = listOfNotNull(
                    machine?.displayName,
                    session.agentLabel.takeIf(String::isNotBlank),
                    session.folderName.takeIf(String::isNotBlank),
                ).joinToString(" · ")
                if (subtitle.isNotEmpty()) {
                    Text(
                        text = subtitle,
                        style = spatialMetaStyle(),
                        color = PicoTheme.colorScheme.labelTertiary,
                        maxLines = 1,
                    )
                }
            }
            Text(
                text = stringResource(agentStateLabelRes(session.foldedState)),
                style = spatialMetaStyle(),
                color = stateColor,
                maxLines = 1,
            )
        }

        val preview = session.reasonPreview ?: session.lastText?.trim()?.take(140)
        if (!preview.isNullOrBlank()) {
            Text(
                text = preview,
                style = spatialBodyStyle(),
                color = PicoTheme.colorScheme.labelSecondary,
                maxLines = 2,
            )
        }

        Row(
            horizontalArrangement = Arrangement.spacedBy(SpatialTokens.GapMin),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            // Max 1 primary filled CTA per panel (CE-010/CE-014)
            Button(
                onClick = onInspect,
                size = ButtonDefaults.Regular,
                modifier = Modifier.spatialHitTarget(),
                colors = if (isPrimaryCta) {
                    ButtonDefaults.buttonColors(
                        containerColor = PicoTheme.colorScheme.fillPrimary,
                        contentColor = PicoTheme.colorScheme.labelPrimaryLight,
                    )
                } else {
                    ButtonDefaults.buttonColors(
                        containerColor = PicoTheme.colorScheme.fillSecondary,
                        contentColor = PicoTheme.colorScheme.labelPrimary,
                    )
                },
            ) {
                Text(text = stringResource(R.string.spacepro_inspect_subwindow), style = spatialBodyStyle(), maxLines = 1)
            }
            Button(
                onClick = onPopOut,
                size = ButtonDefaults.Regular,
                modifier = Modifier.spatialHitTarget(),
                leadingIcon = { SpatialLeadingIcon(R.drawable.ic_spacepro_popout) },
            ) {
                Text(text = stringResource(R.string.spacepro_popout_window), style = spatialBodyStyle(), maxLines = 1)
            }
            if (onOpenRemoteScreen != null) {
                Button(
                    onClick = onOpenRemoteScreen,
                    size = ButtonDefaults.Regular,
                    modifier = Modifier.spatialHitTarget(),
                    leadingIcon = { SpatialLeadingIcon(R.drawable.ic_spacepro_screen) },
                ) {
                    Text(text = stringResource(R.string.spacepro_open_remote_screen), style = spatialBodyStyle(), maxLines = 1)
                }
            }
        }
    }
}
