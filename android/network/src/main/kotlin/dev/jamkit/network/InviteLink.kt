package dev.jamkit.network

import java.net.URI
import java.net.URLDecoder
import java.net.URLEncoder
import java.nio.charset.StandardCharsets.UTF_8

/** An invitation carries room admission and a server address, never authentication or TLS trust. */
class InviteLink private constructor(val endpoint: ServerEndpoint, val code: String) {
    fun encode(): String = "jamkit://join/$code?host=${URLEncoder.encode(endpoint.host, UTF_8.name())}&port=${endpoint.port}"
    override fun toString() = "InviteLink(server=$endpoint, code=<redacted>)"
    companion object {
        const val MAX_LENGTH = 1024
        private val codePattern = Regex("[A-Za-z0-9_-]{1,128}")
        fun create(endpoint: ServerEndpoint, code: String): InviteLink {
            require(codePattern.matches(code)) { "Invalid invite code" }
            return InviteLink(endpoint, code)
        }
        fun parse(value: String): InviteLink? = try {
            require(value.length in 1..MAX_LENGTH && value.all { it.code in 33..126 })
            val uri = URI(value)
            require(uri.scheme == "jamkit" && uri.rawAuthority == "join" && uri.rawFragment == null)
            val code = uri.rawPath?.removePrefix("/") ?: error("Missing code")
            require(uri.rawPath == "/$code" && codePattern.matches(code))
            val parts = (uri.rawQuery ?: error("Missing endpoint")).split('&')
            require(parts.size == 2)
            val parameters = parts.map { part ->
                val pair = part.split('='); require(pair.size == 2); pair[0] to pair[1]
            }.toMap()
            require(parameters.keys == setOf("host", "port"))
            val host = URLDecoder.decode(parameters.getValue("host"), UTF_8.name())
            require(host.all { it.code in 33..126 })
            val port = parameters.getValue("port")
            require(Regex("[1-9][0-9]{0,4}").matches(port))
            create(ServerEndpoint(host, port.toInt()), code)
        } catch (_: Exception) { null }

        /** Parse the existing canonical host:port form without accepting resolver URLs or user info. */
        fun forServer(server: String, code: String): InviteLink? = try {
            val uri = URI("https://$server")
            require(uri.rawUserInfo == null && uri.rawPath.isNullOrEmpty() && uri.rawQuery == null && uri.rawFragment == null)
            val host = uri.host ?: error("Missing host")
            create(ServerEndpoint(host.removeSurrounding("[", "]"), uri.port), code)
        } catch (_: Exception) { null }
    }
}
