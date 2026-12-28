package com.xdesk.mobile.data

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.doubleOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.longOrNull

internal val apiJson = Json { ignoreUnknownKeys = true }

internal fun parseApiObject(body: String): JsonObject = apiJson.parseToJsonElement(body).jsonObject

internal fun JsonObject.string(name: String, default: String = ""): String = (get(name) as? JsonPrimitive)?.contentOrNull ?: default

internal fun JsonObject.boolean(name: String, default: Boolean = false): Boolean = (get(name) as? JsonPrimitive)?.booleanOrNull ?: default

internal fun JsonObject.long(name: String): Long? = (get(name) as? JsonPrimitive)?.longOrNull

// SharedPreferences keys keep Android JSONStringer's slash escaping.
internal fun storedJsonKey(vararg parts: String): String =
    JsonArray(parts.map { JsonPrimitive(it) }).toString().replace("/", "\\/")
internal fun JsonObject.int(name: String, default: Int = 0): Int = (get(name) as? JsonPrimitive)?.intOrNull ?: default

internal fun JsonObject.double(name: String): Double? = (get(name) as? JsonPrimitive)?.doubleOrNull

internal fun JsonObject.text(name: String): String? = (get(name) as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull

internal fun JsonObject.flag(name: String): Boolean? = (get(name) as? JsonPrimitive)
    ?.takeUnless { it.isString }?.booleanOrNull

internal fun JsonObject.wireInt(name: String): Int? = (get(name) as? JsonPrimitive)
    ?.takeUnless { it.isString }?.intOrNull
