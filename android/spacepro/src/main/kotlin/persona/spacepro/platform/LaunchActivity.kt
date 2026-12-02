package persona.spacepro.platform

import android.content.Context
import android.content.Intent
import android.os.Bundle
import com.pico.spatial.ui.platform.stub.SpatialLaunchActivity
import persona.spacepro.hooks.PicoOsHooks
import persona.spacepro.i18n.SpatialLocale
import persona.spacepro.state.SpatialAppController

class LaunchActivity : SpatialLaunchActivity() {
    override fun attachBaseContext(newBase: Context) {
        super.attachBaseContext(SpatialLocale.wrapContext(newBase))
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        dispatchIncoming(intent)
    }

    override fun onNewIntent(intent: Intent) {
        super.onNewIntent(intent)
        setIntent(intent)
        dispatchIncoming(intent)
    }

    private fun dispatchIncoming(intent: Intent?) {
        val command = PicoOsHooks.resolveIntent(intent) ?: return
        SpatialAppController.shared.handleIncomingCommand(applicationContext, command)
    }
}
