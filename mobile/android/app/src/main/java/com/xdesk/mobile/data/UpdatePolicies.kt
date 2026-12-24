package com.xdesk.mobile.data

import org.json.JSONObject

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
        fun parse(json: JSONObject): UpdatePolicies {
            val array = json.getJSONArray("devices")
            return UpdatePolicies(
                json.getString("account_id"),
                channelFromWire(json.getString("account_update_channel")),
                json.optString("local_device_id"),
                (0 until array.length()).map { index ->
                    val item = array.getJSONObject(index)
                    DeviceUpdatePolicy(
                        item.getString("device_id"),
                        item.getString("update_policy_epoch"),
                        item.getString("update_channel"),
                        item.getBoolean("update_channel_locked"),
                        item.getLong("update_channel_rev"),
                        channelFromWire(item.getString("effective_update_channel")),
                        item.getString("reported_update_channel"),
                        if (item.isNull("reported_update_channel_rev")) null else item.getLong("reported_update_channel_rev"),
                        item.getString("reported_update_version"),
                        item.getInt("reported_build_code"),
                        item.optString("latest_update_task_status"),
                        item.optString("latest_update_task_version"),
                    )
                },
            )
        }
    }
}
