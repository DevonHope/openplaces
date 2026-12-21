package app.openplaces

import app.openplaces.data.ApiClient
import app.openplaces.data.EventHub
import app.openplaces.data.LiveStatus
import app.openplaces.data.ServerEvent
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.onStart
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Test
import java.util.concurrent.atomic.AtomicInteger

class EventHubTest {
    private val client = ApiClient("https://maps.example.org", Fixtures.TOKEN)

    @Test fun oneConnectionForEveryScreenAndStatusFollowsIt() = runBlocking {
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        val opened = AtomicInteger()
        val upstream = MutableSharedFlow<ServerEvent>()
        val hub = EventHub(scope, { client }, open = { upstream.onStart { opened.incrementAndGet() } })
        try {
            assertEquals(LiveStatus.Off, hub.status.value)
            val map = launch { hub.events().collect {} }
            val regions = launch { hub.events().collect {} }
            withTimeout(5_000) { hub.status.first { it == LiveStatus.Connecting } }
            withTimeout(5_000) { while (upstream.subscriptionCount.value == 0) delay(10) }
            upstream.emit(ServerEvent.Connected)
            withTimeout(5_000) { hub.status.first { it == LiveStatus.Connected } }
            upstream.emit(ServerEvent.Disconnected(4_000))
            assertEquals(LiveStatus.Reconnecting(4), withTimeout(5_000) { hub.status.first { it is LiveStatus.Reconnecting } })
            assertEquals(1, opened.get())

            // Both screens leave: the connection closes after the grace period.
            map.cancel(); regions.cancel()
            withTimeout(EventHub.GRACE_MS + 5_000) { hub.status.first { it == LiveStatus.Off } }
            assertEquals(0, upstream.subscriptionCount.value)
        } finally {
            scope.cancel()
        }
    }

    @Test fun noServerNoStream() = runBlocking {
        val hub = EventHub(CoroutineScope(Dispatchers.Default), { null })
        assertEquals(emptyList<ServerEvent>(), mutableListOf<ServerEvent>().also { l -> hub.events().collect { l += it } })
    }
}
