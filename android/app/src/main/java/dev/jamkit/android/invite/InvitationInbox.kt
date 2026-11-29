package dev.jamkit.android.invite

import dev.jamkit.network.InviteLink
import java.util.UUID
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow

/** Owner-dispatcher, memory-only incoming navigation. Receiving a link never performs an RPC. */
data class IncomingInvitation(val id: String, val link: InviteLink?)
class InvitationInbox {
    private val mutable = MutableStateFlow<IncomingInvitation?>(null)
    val state = mutable.asStateFlow()
    fun receive(value: String) {
        mutable.value = IncomingInvitation(UUID.randomUUID().toString(), InviteLink.parse(value))
    }
    fun dismiss(id: String) { if (mutable.value?.id == id) mutable.value = null }
}
