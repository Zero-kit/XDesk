package com.xdesk.mobile.data

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject

internal fun UpdateChannel.wireName(): String = if (this == UpdateChannel.Preview) "preview" else "stable"

internal fun channelFromWire(value: String): UpdateChannel =
    if (value == "preview") UpdateChannel.Preview else UpdateChannel.Stable

internal data class DeviceUpdatePolicy(
    val id: String,
    val epoch: String,
    val overrideChannel: String,
    val locked: Boolean,
    val revision: Long,
    val effective: UpdateChannel,
    val reportedChannel: String,
    val reportedRevision: Long?,
    val reportedVersion: String,
    val reportedBuildCode: Int,
    val taskStatus: String = "",
    val taskVersion: String = "",
)

internal data class UpdatePolicies(
    val accountId: String,
    val default: UpdateChannel,
    val localDeviceId: String,
    val devices: List<DeviceUpdatePolicy>,
) {
    companion object {
        fun parse(json: JsonObject): UpdatePolicies {
            val response = apiJson.decodeFromJsonElement(PolicyResponse.serializer(), json)
            return UpdatePolicies(
                response.accountId, channelFromWire(response.channel), response.localDeviceId,
                response.devices.map { item ->
                    DeviceUpdatePolicy(
                        item.id, item.epoch, item.channel, item.locked, item.revision,
                        channelFromWire(item.effective), item.reportedChannel, item.reportedRevision,
                        item.reportedVersion, item.reportedBuildCode, item.taskStatus, item.taskVersion,
                    )
                },
            )
        }
    }
}

@Serializable
private data class PolicyResponse(
    @SerialName("account_id") val accountId: String,
    @SerialName("account_update_channel") val channel: String,
    @SerialName("local_device_id") val localDeviceId: String = "",
    val devices: List<DevicePolicyResponse>,
)

@Serializable
private data class DevicePolicyResponse(
    @SerialName("device_id") val id: String,
    @SerialName("update_policy_epoch") val epoch: String,
    @SerialName("update_channel") val channel: String,
    @SerialName("update_channel_locked") val locked: Boolean,
    @SerialName("update_channel_rev") val revision: Long,
    @SerialName("effective_update_channel") val effective: String,
    @SerialName("reported_update_channel") val reportedChannel: String,
    @SerialName("reported_update_channel_rev") val reportedRevision: Long? = null,
    @SerialName("reported_update_version") val reportedVersion: String,
    @SerialName("reported_build_code") val reportedBuildCode: Int,
    @SerialName("latest_update_task_status") val taskStatus: String = "",
    @SerialName("latest_update_task_version") val taskVersion: String = "",
)
