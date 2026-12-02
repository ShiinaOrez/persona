package persona.spacepro.remote

import persona.spacepro.pairing.PairingInputParser
import java.net.InetSocketAddress
import java.net.URI
import java.net.URLEncoder
import java.nio.ByteBuffer
import java.nio.ByteOrder
import java.nio.charset.StandardCharsets
import java.security.MessageDigest
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import java.util.Base64
import javax.net.ssl.SNIHostName
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLSocket
import javax.net.ssl.X509TrustManager

/**
 * Remote desktop / RFB 3.8 helpers for Persona's independent spatial Remote Screen window.
 * Supports both hub-relayed `/screen/<machine-id>` views and direct RFB/VNC host specifications.
 */
object RfbProtocol {
    const val CLIENT_VERSION_3_8 = "RFB 003.008\n"
    const val SECURITY_NONE = 1
    const val SECURITY_VNC_AUTH = 2
    const val SECURITY_APPLE_DH = 30
    const val DEFAULT_VNC_PORT = 5900

    data class RfbVersion(val major: Int, val minor: Int)

    data class VncAddress(val host: String, val port: Int)

    data class ServerInitHeader(
        val width: Int,
        val height: Int,
        val bitsPerPixel: Int,
        val depth: Int,
        val desktopName: String,
    )

    /**
     * Builds the hub-served `/screen/<machine-id>` URL with token kept strictly in the fragment.
     * Emits only the keys consumed and stripped by `web/src/modules/screen-share/screen.ts` (`token`, `name`, `embed`).
     * Interactive vs. view-only control is toggled live via `window.personaScreen?.setControl(...)`.
     */
    fun buildHubScreenUrl(
        hubBaseUrl: String,
        machineId: String,
        machineName: String,
        token: String,
    ): String {
        val base = hubBaseUrl.trim().trimEnd('/')
        val encodedMachine = encodePathSegment(machineId)
        val encodedName = URLEncoder.encode(machineName, StandardCharsets.UTF_8.name())
        val encodedToken = URLEncoder.encode(token, StandardCharsets.UTF_8.name())
        return "$base/screen/$encodedMachine#token=$encodedToken&name=$encodedName&embed=1"
    }

    /** Constant-time SPKI SHA-256 (unpadded Base64URL) match against a paired hub's pinned TLS fingerprint. */
    fun matchesSpkiFingerprint(spkiEncoded: ByteArray, expectedPin: String?): Boolean {
        val pin = expectedPin?.trim()?.takeIf(String::isNotEmpty) ?: return false
        val expectedBytes = runCatching { Base64.getUrlDecoder().decode(pin) }.getOrNull() ?: return false
        if (expectedBytes.size != 32) return false
        val actualDigest = MessageDigest.getInstance("SHA-256").digest(spkiEncoded)
        return MessageDigest.isEqual(expectedBytes, actualDigest)
    }

    /**
     * Performs a lightweight TLS handshake (sending zero HTTP bytes or credentials) to verify the target
     * hub's live leaf certificate matches [expectedPin] before WebView loads an authenticated `#token=` URL.
     */
    fun verifyPinnedHubTls(hubUrl: String, expectedPin: String, timeoutMs: Int = 5_000): Boolean {
        val uri = runCatching { URI(hubUrl.trim()) }.getOrNull() ?: return false
        if (!uri.scheme.equals("https", ignoreCase = true)) return false
        val host = uri.host?.takeIf(String::isNotBlank) ?: return false
        val port = if (uri.port > 0) uri.port else 443

        val pinManager = object : X509TrustManager {
            override fun checkClientTrusted(chain: Array<X509Certificate>?, authType: String?) {
                throw CertificateException("Client auth not supported")
            }

            override fun checkServerTrusted(chain: Array<X509Certificate>?, authType: String?) {
                val leaf = chain?.firstOrNull() ?: throw CertificateException("Missing server certificate")
                if (!matchesSpkiFingerprint(leaf.publicKey.encoded, expectedPin)) {
                    throw CertificateException("Server SPKI fingerprint mismatch")
                }
            }

            override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
        }

        return runCatching {
            val sslContext = SSLContext.getInstance("TLS").apply {
                init(null, arrayOf(pinManager), null)
            }
            (sslContext.socketFactory.createSocket() as SSLSocket).use { socket ->
                socket.soTimeout = timeoutMs
                if (!isIpLiteral(host)) {
                    socket.sslParameters = socket.sslParameters.apply {
                        serverNames = listOf(SNIHostName(host))
                    }
                }
                socket.connect(InetSocketAddress(host, port), timeoutMs)
                socket.startHandshake()
                val leaf = socket.session.peerCertificates.firstOrNull() as? X509Certificate ?: return false
                matchesSpkiFingerprint(leaf.publicKey.encoded, expectedPin)
            }
        }.getOrDefault(false)
    }

    /** Formats a URL's `"host:port"` origin key matching `HubPairingClient.systemTrustedOrigin`, canonicalizing IPv6 literals. */
    fun originKey(rawUrl: String): String? {
        val uri = runCatching { URI(rawUrl.trim()) }.getOrNull() ?: return null
        val rawHost = uri.host?.lowercase()?.takeIf(String::isNotBlank) ?: return null
        val port = when {
            uri.port > 0 -> uri.port
            uri.scheme.equals("https", ignoreCase = true) -> 443
            uri.scheme.equals("http", ignoreCase = true) -> 80
            else -> return null
        }
        val bare = rawHost.trim('[', ']')
        val canonicalHost = if (bare.contains(':')) {
            val v6 = PairingInputParser.parseIpv6Bytes(bare) ?: return null
            "[${PairingInputParser.canonicalizeIpv6(v6)}]"
        } else {
            bare
        }
        return "$canonicalHost:$port"
    }

    /**
     * Allows HTTPS origins and private/loopback LAN/Tailscale HTTP origins only; rejects cleartext
     * public HTTP URLs before a WebView can transmit authenticated `#token=` fragments.
     */
    fun isAllowedHubScreenUrl(rawUrl: String): Boolean {
        val uri = runCatching { URI(rawUrl.trim()) }.getOrNull() ?: return false
        val scheme = uri.scheme?.lowercase() ?: return false
        val host = uri.host?.takeIf(String::isNotBlank) ?: return false
        if (!PairingInputParser.isSafeHostLiteralOrName(host)) return false
        return when (scheme) {
            "https" -> true
            "http" -> PairingInputParser.isPrivateOrLoopbackHost(host)
            else -> false
        }
    }

    /** Restricts WebView navigations strictly to the same scheme + host:port origin as [allowedHubUrl]. */
    fun isSameHubOrigin(candidateUrl: String?, allowedHubUrl: String): Boolean {
        val candidate = candidateUrl?.trim()?.takeIf(String::isNotEmpty) ?: return false
        val candUri = runCatching { URI(candidate) }.getOrNull() ?: return false
        val allowedUri = runCatching { URI(allowedHubUrl.trim()) }.getOrNull() ?: return false
        val candScheme = candUri.scheme?.lowercase() ?: return false
        val allowedScheme = allowedUri.scheme?.lowercase() ?: return false
        if (candScheme != allowedScheme) return false
        val candOrigin = originKey(candidate) ?: return false
        val allowedOrigin = originKey(allowedHubUrl) ?: return false
        return candOrigin == allowedOrigin
    }

    private fun isIpLiteral(host: String): Boolean =
        host.contains(':') || host.matches(Regex("""\d{1,3}(\.\d{1,3}){3}"""))

    /** Parses `host` or `host:port` (including bracketed IPv6 `[::1]:5900`). */
    fun parseVncAddress(raw: String): VncAddress? {
        val trimmed = raw.trim().removePrefix("vnc://").trimEnd('/')
        if (trimmed.isEmpty() || trimmed.any(Char::isWhitespace)) return null
        if (trimmed.startsWith('[')) {
            val close = trimmed.indexOf(']')
            if (close <= 1) return null
            val host = trimmed.substring(1, close)
            val rest = trimmed.substring(close + 1)
            val port = when {
                rest.isEmpty() -> DEFAULT_VNC_PORT
                rest.startsWith(':') -> rest.drop(1).toIntOrNull()?.takeIf { it in 1..65535 } ?: return null
                else -> return null
            }
            return VncAddress(host, port)
        }
        val colon = trimmed.lastIndexOf(':')
        if (colon > 0) {
            val host = trimmed.substring(0, colon)
            val port = trimmed.substring(colon + 1).toIntOrNull()?.takeIf { it in 1..65535 } ?: return null
            return VncAddress(host, port)
        }
        return VncAddress(trimmed, DEFAULT_VNC_PORT)
    }

    fun parseVersionBanner(banner: String): RfbVersion? {
        val match = Regex("^RFB (\\d{3})\\.(\\d{3})\\r?\\n?$").matchEntire(banner) ?: return null
        return RfbVersion(match.groupValues[1].toInt(), match.groupValues[2].toInt())
    }

    fun selectSecurityType(offered: List<Int>): Int? = when {
        SECURITY_NONE in offered -> SECURITY_NONE
        SECURITY_VNC_AUTH in offered -> SECURITY_VNC_AUTH
        SECURITY_APPLE_DH in offered -> SECURITY_APPLE_DH
        else -> null
    }

    fun parseServerInit(bytes: ByteArray): ServerInitHeader? {
        if (bytes.size < 24) return null
        val buf = ByteBuffer.wrap(bytes).order(ByteOrder.BIG_ENDIAN)
        val width = buf.short.toInt() and 0xFFFF
        val height = buf.short.toInt() and 0xFFFF
        val bpp = buf.get().toInt() and 0xFF
        val depth = buf.get().toInt() and 0xFF
        buf.position(20)
        val nameLen = buf.int
        if (nameLen < 0 || bytes.size < 24 + nameLen) return null
        val nameBytes = ByteArray(nameLen)
        buf.get(nameBytes)
        return ServerInitHeader(
            width = width,
            height = height,
            bitsPerPixel = bpp,
            depth = depth,
            desktopName = String(nameBytes, StandardCharsets.UTF_8),
        )
    }

    fun buildFramebufferUpdateRequest(
        incremental: Boolean,
        x: Int,
        y: Int,
        width: Int,
        height: Int,
    ): ByteArray = ByteBuffer.allocate(10).order(ByteOrder.BIG_ENDIAN).apply {
        put(3.toByte())
        put(if (incremental) 1.toByte() else 0.toByte())
        putShort(x.toShort())
        putShort(y.toShort())
        putShort(width.toShort())
        putShort(height.toShort())
    }.array()

    fun buildPointerEvent(buttonMask: Int, x: Int, y: Int): ByteArray =
        ByteBuffer.allocate(6).order(ByteOrder.BIG_ENDIAN).apply {
            put(5.toByte())
            put(buttonMask.toByte())
            putShort(x.toShort())
            putShort(y.toShort())
        }.array()

    fun buildKeyEvent(down: Boolean, keysym: Int): ByteArray =
        ByteBuffer.allocate(8).order(ByteOrder.BIG_ENDIAN).apply {
            put(4.toByte())
            put(if (down) 1.toByte() else 0.toByte())
            putShort(0)
            putInt(keysym)
        }.array()

    private fun encodePathSegment(segment: String): String =
        URLEncoder.encode(segment, StandardCharsets.UTF_8.name()).replace("+", "%20")
}
