package app.openplaces.ui.overlays

import android.graphics.Bitmap
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.Path
import android.graphics.PointF
import android.graphics.RectF
import androidx.compose.foundation.Image
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.unit.dp
import app.openplaces.data.ApiClient
import app.openplaces.data.ApiException
import app.openplaces.data.MeshNode
import app.openplaces.data.MeshNodeDetail
import app.openplaces.data.MeshSpots
import app.openplaces.data.MeshText
import app.openplaces.ui.Intents
import app.openplaces.ui.MainViewModel
import app.openplaces.ui.MapOverlay
import app.openplaces.ui.OverlayContext
import app.openplaces.ui.OverlayCredit
import app.openplaces.ui.Viewport
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.launch
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.buildJsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonArray
import kotlinx.serialization.json.putJsonObject
import org.maplibre.android.maps.MapLibreMap
import org.maplibre.android.maps.Style
import org.maplibre.android.style.expressions.Expression
import org.maplibre.android.style.layers.CircleLayer
import org.maplibre.android.style.layers.FillLayer
import org.maplibre.android.style.layers.LineLayer
import org.maplibre.android.style.layers.Property
import org.maplibre.android.style.layers.PropertyFactory
import org.maplibre.android.style.layers.SymbolLayer
import org.maplibre.android.style.sources.GeoJsonSource

/**
 * Meshtastic nodes from public mesh data: hexagons for routers and repeaters, diamonds for
 * clients, coloured by how recently they were heard (the oldest hollow). One marker per shared
 * position, with a list to pick from; the selected node gets its precision circle and links.
 * Nothing is stored on the phone.
 */
class MeshtasticOverlay(
    private val scope: CoroutineScope,
    private val api: () -> ApiClient?,
) : MapOverlay {
    override val id = ID
    override val label = "Meshtastic nodes"
    override val credit = OverlayCredit(
        listOf("Mesh nodes: " to null, "MeshMap.net" to SOURCE, ", " to null, "Meshtastic" to "https://meshtastic.org/", " public MQTT" to null),
    )
    override var note by mutableStateOf<String?>(null); private set

    private var selected by mutableStateOf<MeshNodeDetail?>(null)
    private var chooser by mutableStateOf<List<MeshNode>?>(null)
    private var spots: List<List<MeshNode>> = emptyList()
    private var on = false
    private var style: Style? = null
    private var ctx: OverlayContext? = null
    private var viewport: Viewport? = null
    private var loading: Job? = null
    private var opening: Job? = null
    private val images = HashMap<String, Bitmap>()

    override fun detach() { style = null; ctx = null }

    override fun add(style: Style, ctx: OverlayContext) {
        this.style = style
        this.ctx = ctx
        for (kind in listOf("router", "client")) for (status in MeshSpots.STATUSES) {
            val bmp = images.getOrPut("$kind-$status") { shape(kind, status, ctx.density) }
            style.addImage("$ID-$kind-$status", bmp)
        }
        for (s in listOf(AREA, LINKS, SPOT, NODES)) style.addSource(GeoJsonSource(s))
        ctx.addBelow(style, FillLayer(AREA, AREA).withProperties(
            PropertyFactory.fillColor(PURPLE), PropertyFactory.fillOpacity(0.12f), PropertyFactory.fillOutlineColor(PURPLE),
        ))
        ctx.addBelow(style, LineLayer(LINKS, LINKS).withProperties(
            PropertyFactory.lineColor(PURPLE), PropertyFactory.lineWidth(1.5f), PropertyFactory.lineOpacity(0.7f),
            PropertyFactory.lineDasharray(arrayOf(3f, 2f)),
        ))
        ctx.addBelow(style, CircleLayer(SPOT, SPOT).withProperties(
            PropertyFactory.circleRadius(14f), PropertyFactory.circleColor(PURPLE), PropertyFactory.circleOpacity(0.25f),
            PropertyFactory.circleStrokeWidth(2f), PropertyFactory.circleStrokeColor(PURPLE),
        ))
        // On top, without ignoring placement: place names make room for the nodes.
        ctx.addOnTop(style, SymbolLayer(NODES, NODES).withProperties(
            PropertyFactory.iconImage(Expression.concat(Expression.literal("$ID-"), Expression.get("kind"), Expression.literal("-"), Expression.get("status"))),
            PropertyFactory.iconAllowOverlap(true),
            PropertyFactory.textField(
                Expression.step(Expression.zoom(), Expression.literal(""), Expression.stop(10, Expression.get("short")), Expression.stop(14, Expression.get("long"))),
            ),
            PropertyFactory.textFont(ctx.font),
            PropertyFactory.textSize(11f),
            PropertyFactory.textOptional(true),
            PropertyFactory.textAnchor(Property.TEXT_ANCHOR_TOP),
            PropertyFactory.textOffset(arrayOf(0f, 0.9f)),
            PropertyFactory.textMaxWidth(9f),
            PropertyFactory.symbolSortKey(Expression.subtract(Expression.literal(0), Expression.get("rank"))),
            PropertyFactory.textColor("#4C1D95"),
            PropertyFactory.textHaloColor("#FFFFFF"),
            PropertyFactory.textHaloWidth(1.6f),
        ))
        ctx.setVisible(style, LAYERS, on)
        draw()
        drawSelected()
    }

    override fun show(style: Style, visible: Boolean) {
        on = visible
        ctx?.setVisible(style, LAYERS, visible)
        if (visible) {
            draw()
            load()
        } else {
            loading?.cancel(); opening?.cancel()
            spots = emptyList(); selected = null; chooser = null; note = null
            draw(); drawSelected()
        }
    }

    override fun onCameraIdle(viewport: Viewport) {
        this.viewport = viewport
        if (on) load()
    }

    /** When the camera stops with the layer on; the server asks the source only when someone looks. */
    private fun load() {
        val client = api() ?: return
        val boxes = viewport?.boxes.orEmpty()
        if (boxes.isEmpty()) return
        loading?.cancel()
        loading = scope.launch {
            try {
                spots = MeshSpots.group(boxes.flatMap { client.meshNodes(it).nodes })
                note = null
                draw()
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                // Keep what is on the map; the next camera move tries again.
                note = if (e is ApiException.Offline) "Mesh nodes need a connection." else "Couldn't load mesh nodes: ${e.message}"
                if (e is ApiException.Offline) {
                    spots = emptyList()
                    draw()
                }
            }
        }
    }

    private fun draw() {
        val s = style ?: return
        val c = ctx ?: return
        val indices = if (c.map.cameraPosition.zoom < MeshSpots.ALL_ZOOM) {
            val points = spots.map { nodes ->
                val p = c.map.projection.toScreenLocation(org.maplibre.android.geometry.LatLng(nodes[0].lat, nodes[0].lon))
                p.x to p.y
            }
            MeshSpots.thin(points, MeshSpots.SPACING_DP * c.density * 2)
        } else {
            spots.indices.toList()
        }
        s.getSourceAs<GeoJsonSource>(NODES)?.setGeoJson(MeshSpots.geoJson(spots, indices))
    }

    override fun onTap(map: MapLibreMap, at: PointF, reachPx: Float): Boolean {
        if (!on) return false
        val f = map.queryRenderedFeatures(RectF(at.x - reachPx, at.y - reachPx, at.x + reachPx, at.y + reachPx), NODES).firstOrNull() ?: return false
        val nodes = f.getNumberProperty("spot")?.toInt()?.let { spots.getOrNull(it) } ?: return false
        if (nodes.size == 1) open(nodes[0].id) else chooser = nodes
        return true
    }

    private fun open(nodeId: String) {
        val client = api() ?: return
        chooser = null
        opening?.cancel()
        opening = scope.launch {
            try {
                selected = client.meshNode(nodeId)
                drawSelected()
            } catch (e: CancellationException) {
                throw e
            } catch (e: ApiException) {
                note = if (e is ApiException.NotFound) "That node wasn't heard for 8 hours." else "Couldn't open the node: " + MainViewModel.userMessage(e)
            }
        }
    }

    private fun close() {
        selected = null
        drawSelected()
    }

    /** The precision circle, the spot and the links: for the selected node only. */
    private fun drawSelected() {
        val s = style ?: return
        val n = selected
        val ring = n?.let { MeshSpots.circle(it.lat, it.lon, it.precisionMeters) }
        s.getSourceAs<GeoJsonSource>(AREA)?.setGeoJson(collection(listOfNotNull(ring?.let { r ->
            feature("Polygon", buildJsonArray { add(JsonArray(r.map { pt(it.first, it.second) })) })
        })))
        s.getSourceAs<GeoJsonSource>(SPOT)?.setGeoJson(collection(listOfNotNull(n?.let { feature("Point", pt(it.lon, it.lat)) })))
        s.getSourceAs<GeoJsonSource>(LINKS)?.setGeoJson(collection(n?.links.orEmpty().map { l ->
            feature("LineString", JsonArray(listOf(pt(n!!.lon, n.lat), pt(l.lon, l.lat))))
        }))
    }

    @OptIn(ExperimentalMaterial3Api::class)
    @Composable
    override fun Content() {
        chooser?.let { nodes ->
            ModalBottomSheet(onDismissRequest = { chooser = null }) {
                Column(Modifier.padding(horizontal = 16.dp)) {
                    Text("${nodes.size} mesh nodes", style = MaterialTheme.typography.titleMedium)
                    Text("They publish the same rounded position.", style = MaterialTheme.typography.bodySmall)
                }
                NodeList(nodes.map { Triple(it.id, it.name, "${if (it.kind == "router") "Router" else "Client"} · ${it.status} · ${MeshText.ago(it.lastHeard)}") })
            }
        }
        selected?.let { n -> Details(n) }
    }

    @Composable
    private fun NodeList(rows: List<Triple<String, String, String>>) {
        LazyColumn(Modifier.padding(bottom = 24.dp)) {
            items(rows, key = { it.first }) { (nodeId, name, sub) ->
                Column(Modifier.fillMaxWidth().clickable { open(nodeId) }.padding(horizontal = 16.dp, vertical = 10.dp)) {
                    Text(name.ifBlank { "!$nodeId" }, style = MaterialTheme.typography.titleSmall)
                    Text(sub, style = MaterialTheme.typography.bodySmall)
                }
                HorizontalDivider()
            }
        }
    }

    @OptIn(ExperimentalMaterial3Api::class)
    @Composable
    private fun Details(n: MeshNodeDetail) {
        val context = LocalContext.current
        ModalBottomSheet(onDismissRequest = ::close) {
            LazyColumn(Modifier.padding(horizontal = 16.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                item {
                    Text(n.name.ifBlank { "!${n.id}" }, style = MaterialTheme.typography.headlineSmall)
                    Text(
                        "${n.shortName} · Meshtastic ${if (n.kind == "router") "router" else "node"} · ${n.status} (${MeshText.status(n.status)})",
                        style = MaterialTheme.typography.bodySmall,
                    )
                }
                val power = listOfNotNull(
                    if (n.externalPower) "Plugged in" else n.batteryLevel?.let { "$it%" },
                    n.voltage?.let { String.format(java.util.Locale.getDefault(), "%.2f V", it) },
                ).joinToString(" · ")
                val rows = listOf(
                    "Last heard" to MeshText.ago(n.lastHeard),
                    "Role" to n.role?.let(MeshText::words),
                    "Hardware" to n.hardware?.replace('_', ' '),
                    "Power" to power.ifEmpty { null },
                    "Altitude" to n.altitude?.let { "${it.toLong()} m" },
                    "Region" to n.region?.replace('_', ' '),
                    "Modem preset" to n.modemPreset?.let(MeshText::words),
                    "Channel" to n.channels.joinToString(", ").ifEmpty { null },
                    "Firmware" to n.firmware,
                    "Running for" to n.uptimeSeconds?.let(MeshText::duration),
                    "Nodes nearby" to n.onlineLocalNodes?.toString(),
                    "Node id" to "!${n.id}",
                ).filter { it.second != null }
                items(rows) { (k, v) ->
                    Row {
                        Text(k, Modifier.width(120.dp), style = MaterialTheme.typography.bodySmall)
                        Text(v!!, style = MaterialTheme.typography.bodyMedium)
                    }
                }
                item {
                    Text("Position", style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(top = 8.dp))
                    Text(
                        "Rounded on purpose: the node is somewhere in or near the shaded circle, within about ${MeshText.metres(n.precisionMeters)} of the marker.",
                        style = MaterialTheme.typography.bodySmall,
                    )
                }
                for ((direction, title) in listOf("via" to "Reached the internet through", "from" to "Passed on")) {
                    val some = n.links.filter { it.direction == direction }
                    if (some.isNotEmpty()) {
                        item { Text("$title (${some.size})", style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(top = 8.dp)) }
                        items(some, key = { direction + it.id }) { l ->
                            Column(Modifier.fillMaxWidth().clickable { open(l.id) }.padding(vertical = 6.dp)) {
                                Text(l.name.ifBlank { "!${l.id}" }, style = MaterialTheme.typography.bodyMedium)
                                Text(MeshText.ago(l.lastHeard), style = MaterialTheme.typography.bodySmall)
                            }
                        }
                    }
                }
                if (n.links.isNotEmpty()) {
                    item { Text("Dashed lines join nodes that reached each other, possibly over several hops.", style = MaterialTheme.typography.bodySmall) }
                }
                item {
                    Text("Key", style = MaterialTheme.typography.titleSmall, modifier = Modifier.padding(top = 8.dp))
                    for ((key, text) in listOf(
                        "router-online" to "router or repeater",
                        "client-online" to "client, " + MeshText.status("online"),
                        "client-recent" to MeshText.status("recent"),
                        "client-stale" to MeshText.status("stale"),
                    )) {
                        images[key]?.let { bmp ->
                            Row(verticalAlignment = androidx.compose.ui.Alignment.CenterVertically) {
                                Image(bmp.asImageBitmap(), contentDescription = null, modifier = Modifier.size(20.dp))
                                Spacer(Modifier.width(8.dp))
                                Text(text, style = MaterialTheme.typography.bodySmall)
                            }
                        }
                    }
                }
                item {
                    Text(
                        "From MeshMap.net",
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.primary,
                        modifier = Modifier.padding(top = 8.dp, bottom = 32.dp).clickable { Intents.openWeb(context, SOURCE) },
                    )
                }
            }
        }
    }

    companion object {
        const val ID = "meshtastic"
        private const val NODES = "$ID-nodes"
        private const val LINKS = "$ID-links"
        private const val AREA = "$ID-area"
        private const val SPOT = "$ID-spot"
        private val LAYERS = listOf(AREA, LINKS, SPOT, NODES)
        private const val SOURCE = "https://meshmap.net/"
        private const val PURPLE = "#7C3AED"
        private val COLORS = mapOf("online" to "#16A34A", "recent" to "#F59E0B", "stale" to "#94A3B8")

        private fun pt(lon: Double, lat: Double) = JsonArray(listOf(JsonPrimitive(lon), JsonPrimitive(lat)))

        private fun feature(type: String, coordinates: kotlinx.serialization.json.JsonElement) = buildJsonObject {
            put("type", "Feature")
            putJsonObject("properties") {}
            putJsonObject("geometry") {
                put("type", type)
                put("coordinates", coordinates)
            }
        }

        private fun collection(features: List<kotlinx.serialization.json.JsonObject>) = buildJsonObject {
            put("type", "FeatureCollection")
            putJsonArray("features") { features.forEach { add(it) } }
        }.toString()

        /** Hexagon (router) or diamond (client), 20 dp, at the screen's density. */
        fun shape(kind: String, status: String, density: Float): Bitmap {
            val size = (20 * density).toInt().coerceAtLeast(10)
            val unit = size / 40f
            val bmp = Bitmap.createBitmap(size, size, Bitmap.Config.ARGB_8888)
            val c = Canvas(bmp)
            val corners = if (kind == "router") 6 else 4
            val r = (if (kind == "router") 16f else 14f) * unit
            val path = Path()
            for (i in 0 until corners) {
                val a = i.toDouble() / corners * 2 * Math.PI - Math.PI / 2
                val x = (size / 2f + r * Math.cos(a)).toFloat()
                val y = (size / 2f + r * Math.sin(a)).toFloat()
                if (i == 0) path.moveTo(x, y) else path.lineTo(x, y)
            }
            path.close()
            val p = Paint(Paint.ANTI_ALIAS_FLAG).apply { strokeJoin = Paint.Join.ROUND }
            p.style = Paint.Style.STROKE; p.strokeWidth = 7 * unit; p.color = android.graphics.Color.WHITE
            c.drawPath(path, p)
            p.style = Paint.Style.FILL
            p.color = if (status == "stale") android.graphics.Color.WHITE else android.graphics.Color.parseColor(COLORS[status] ?: COLORS.getValue("stale"))
            c.drawPath(path, p)
            p.style = Paint.Style.STROKE; p.strokeWidth = 3.5f * unit
            p.color = android.graphics.Color.parseColor(if (status == "stale") "#64748B" else "#1E293B")
            c.drawPath(path, p)
            if (kind == "router") {
                p.style = Paint.Style.FILL; p.color = android.graphics.Color.parseColor("#1E293B")
                c.drawCircle(size / 2f, size / 2f, 4.5f * unit, p)
            }
            return bmp
        }
    }
}
