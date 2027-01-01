package app.openplaces.ui

import android.app.DatePickerDialog
import android.app.TimePickerDialog
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.IntrinsicSize
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxHeight
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.size
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.rounded.Edit
import androidx.compose.material.icons.rounded.ExpandLess
import androidx.compose.material.icons.rounded.ExpandMore
import androidx.compose.material.icons.rounded.Warning
import androidx.compose.material3.Icon
import androidx.compose.material3.minimumInteractiveComponentSize
import androidx.compose.material3.FilterChip
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalLocale
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.unit.dp
import app.openplaces.data.DirectionsText
import app.openplaces.data.Leg
import app.openplaces.data.PlaceLinksText
import app.openplaces.data.RideCall
import app.openplaces.data.Route
import app.openplaces.data.TransitRoute
import app.openplaces.data.TransitText
import app.openplaces.data.TripPages
import java.time.Instant
import java.time.LocalDate
import java.time.LocalDateTime
import java.time.OffsetDateTime
import java.time.ZoneId
import java.time.format.DateTimeFormatter
import java.util.Locale

/** When to go and what to prefer, for transit trips. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun TransitOptions(vm: MainViewModel) {
    val d = vm.directions
    val w = d.transit
    val context = LocalContext.current
    val zone = ((d.results["transit"] as? ModeResult.Routes)?.answer?.timezone)?.let { runCatching { ZoneId.of(it) }.getOrNull() } ?: ZoneId.systemDefault()
    fun nowThere() = LocalDateTime.now(zone).withSecond(0).withNano(0).format(DateTimeFormatter.ofPattern("yyyy-MM-dd'T'HH:mm"))
    Column(verticalArrangement = Arrangement.spacedBy(2.dp)) {
        Choices("Leave") {
            listOf("now" to "now", "depart" to "at", "arrive" to "to arrive by").forEach { (k, t) ->
                FilterChip(selected = w.whenKind == k, onClick = { d.setWhen(k, ::nowThere) }, label = { Text(t) })
            }
        }
        if (w.whenKind != "now") {
            val at = w.time?.let { runCatching { LocalDateTime.parse(it) }.getOrNull() } ?: LocalDateTime.now(zone)
            TextButton(onClick = {
                DatePickerDialog(context, { _, y, mo, day ->
                    TimePickerDialog(context, { _, h, min ->
                        d.setTime(LocalDateTime.of(y, mo + 1, day, h, min).format(DateTimeFormatter.ofPattern("yyyy-MM-dd'T'HH:mm")))
                    }, at.hour, at.minute, true).show()
                }, at.year, at.monthValue - 1, at.dayOfMonth).show()
            }) { Text(at.format(DateTimeFormatter.ofPattern("EEE d MMM, HH:mm", LocalLocale.current.platformLocale))); Spacer(Modifier.width(6.dp)); Icon(Icons.Rounded.Edit, contentDescription = "Change", Modifier.size(18.dp)) }
            Text("On the clock where the trip starts.", style = MaterialTheme.typography.labelSmall)
        }
        Choices("Prefer") {
            listOf("" to "the fastest", "changes" to "fewer changes", "walking" to "less walking").forEach { (k, t) ->
                FilterChip(selected = w.prefer == k, onClick = { d.setPrefer(k) }, label = { Text(t) })
            }
        }
        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            FilterChip(selected = w.wheelchair, onClick = { d.setWheelchair(!w.wheelchair) }, label = { Text("Step-free") })
            FilterChip(selected = w.bikeToStop, onClick = { d.setBikeToStop(!w.bikeToStop) }, label = { Text("Bike to the first stop") })
        }
    }
}

/** Trips found: cards in order of departure (the best selected), the chosen one with its legs below it. */
@OptIn(ExperimentalLayoutApi::class)
@Composable
fun TransitAnswer(vm: MainViewModel) {
    val d = vm.directions
    val r = d.current as? ModeResult.Routes ?: return
    val a = r.answer
    val far = { m: Double -> DirectionsText.distance(m, d.miles) }
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        r.note?.let { Text(it, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall) }
        a.notes.forEach { Notice(it) }
        TransitText.zoneNote(a.timezone, Instant.now())?.let { Text(it, style = MaterialTheme.typography.bodySmall) }
        if (a.earlier != null) {
            TextButton(onClick = { d.more("earlier") }, enabled = d.paging == null) { Text(if (d.paging == "earlier") "Looking\u2026" else "Earlier") }
        }
        val today = a.timezone?.let { runCatching { LocalDate.now(ZoneId.of(it)) }.getOrNull() } ?: LocalDate.now()
        var shownDay = today.toString()
        a.routes.forEachIndexed { i, t ->
            val day = t.departs?.take(10).orEmpty()
            if (day.isNotEmpty() && day != shownDay) {
                shownDay = day
                Text(dayLabel(day), style = MaterialTheme.typography.labelMedium, modifier = Modifier.padding(top = 4.dp))
            }
            TripCard(t, selected = i == d.chosen, best = i == a.best, far = far) { d.choose(i) }
            if (i == d.chosen) TripLegs(vm, t, far)
        }
        if (a.later != null) {
            TextButton(onClick = { d.more("later") }, enabled = d.paging == null) { Text(if (d.paging == "later") "Looking\u2026" else "Later") }
        }
        if (d.paging != null) LinearProgressIndicator(Modifier.fillMaxWidth())
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                a.liveAt?.let { "With live data as of ${localTime(it)}." } ?: "Planned times.",
                style = MaterialTheme.typography.bodySmall,
            )
            if (d.transit.whenKind == "now") TextButton(onClick = { d.plan() }) { Text("Look again") }
        }
        if (a.credits.isNotEmpty()) Text("Trips: " + a.credits.joinToString(", ") + ".", style = MaterialTheme.typography.labelSmall)
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun TripCard(t: Route, selected: Boolean, best: Boolean, far: (Double) -> String, onClick: () -> Unit) {
    ChoiceCard(selected = selected, onClick = onClick) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text("${TransitText.clock(t.departs)} \u2013 ${TransitText.clock(t.arrives)}", fontWeight = FontWeight.SemiBold, modifier = Modifier.weight(1f))
            if (best) Text("best", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.primary)
            Spacer(Modifier.width(8.dp))
            Text(DirectionsText.duration(t.duration), style = MaterialTheme.typography.bodyMedium)
        }
        FlowRow(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalArrangement = Arrangement.spacedBy(4.dp), itemVerticalAlignment = Alignment.CenterVertically) {
            TripPages.chain(t).forEachIndexed { i, l ->
                if (i > 0) Text("\u203a", style = MaterialTheme.typography.bodyMedium)
                val ride = l.ride
                if (ride != null) LineSign(ride.route) else Icon(modeIcon(l.mode), contentDescription = DirectionsText.modeLabel(l.mode), Modifier.size(18.dp))
            }
        }
        Text(TripPages.summary(t, far), style = MaterialTheme.typography.bodySmall)
    }
}

@Composable
fun LineSign(r: TransitRoute) {
    Text(
        TransitText.signText(r.sign), fontWeight = FontWeight.Bold, style = MaterialTheme.typography.labelLarge,
        color = Color(android.graphics.Color.parseColor(TransitText.color(r.textColor, "#FFFFFF"))),
        modifier = Modifier.background(Color(android.graphics.Color.parseColor(TransitText.color(r.color, TransitText.kind(r.kind).color))), RoundedCornerShape(6.dp))
            .padding(horizontal = 7.dp, vertical = 2.dp),
    )
}

/** The chosen trip, leg by leg: walks, rides with their stops, changes. */
@Composable
private fun TripLegs(vm: MainViewModel, t: Route, far: (Double) -> String) {
    val legs = TripPages.legsToShow(t)
    Column(Modifier.padding(start = 12.dp, top = 4.dp, bottom = 12.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        legs.forEachIndexed { i, l ->
            if (l.ride != null) RideBlock(vm, l, stays = legs.getOrNull(i + 1)?.ride?.stay == true)
            else WalkBlock(vm, l, last = i == legs.size - 1, far = far)
        }
    }
}

@Composable
private fun RideBlock(vm: MainViewModel, l: Leg, stays: Boolean) {
    val ride = l.ride ?: return
    val color = Color(android.graphics.Color.parseColor(TransitText.color(ride.route.color, TransitText.kind(ride.route.kind).color)))
    Row(Modifier.fillMaxWidth().height(IntrinsicSize.Min)) {
        Box(Modifier.width(5.dp).fillMaxHeight().background(color, RoundedCornerShape(3.dp)))
        Spacer(Modifier.width(10.dp))
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            if (ride.stay) {
                Text("Stay on board", fontWeight = FontWeight.SemiBold)
                Text("It goes on from ${ride.from.stop.name} at ${TransitText.clock(ride.from.expected ?: ride.from.planned)} as", style = MaterialTheme.typography.bodySmall)
            } else {
                Call(vm, ride.route.feed, ride.from, null)
            }
            Row(verticalAlignment = Alignment.CenterVertically, modifier = Modifier.clickable {
                vm.transitOverlay.openTrip(ride.route.feed, ride.trip, ride.date, ride.start)
            }) {
                LineSign(ride.route)
                Spacer(Modifier.width(6.dp))
                Text(ride.headsign.orEmpty(), style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(1f))
            }
            Text(
                listOfNotNull(ride.agency, DirectionsText.duration(l.duration), if (ride.live) "live" else "planned times").joinToString(" · "),
                style = MaterialTheme.typography.labelSmall,
            )
            ride.alerts.forEach { a ->
                var open by remember { mutableStateOf(false) }
                Column(Modifier.fillMaxWidth().background(MaterialTheme.colorScheme.tertiaryContainer, RoundedCornerShape(12.dp)).clickable { open = !open }.padding(8.dp)) {
                    Row {
                        Icon(Icons.Rounded.Warning, contentDescription = null, tint = MaterialTheme.colorScheme.onTertiaryContainer, modifier = Modifier.size(18.dp))
                        Spacer(Modifier.width(8.dp))
                        Text(a.title, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.onTertiaryContainer)
                    }
                    if (open) {
                        a.text?.let { Text(it, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onTertiaryContainer) }
                        a.url?.takeIf { PlaceLinksText.isWebUrl(it) }?.let { u ->
                            val context = LocalContext.current
                            Text("More", color = MaterialTheme.colorScheme.primary, style = MaterialTheme.typography.bodySmall,
                                modifier = Modifier.clickable { Intents.openWeb(context, u) }.minimumInteractiveComponentSize())
                        }
                    }
                }
            }
            if (ride.between.isNotEmpty()) {
                var open by remember { mutableStateOf(false) }
                Row(Modifier.fillMaxWidth().clickable { open = !open }.heightIn(min = 40.dp), verticalAlignment = Alignment.CenterVertically) {
                    Text("${ride.between.size} stop${if (ride.between.size == 1) "" else "s"} between", style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(1f))
                    Icon(if (open) Icons.Rounded.ExpandLess else Icons.Rounded.ExpandMore, contentDescription = if (open) "Hide them" else "Show them")
                }
                if (open) ride.between.forEach { Call(vm, ride.route.feed, it, null) }
            }
            if (!stays) Call(vm, ride.route.feed, ride.to, "get off")
        }
    }
}

/** A stop of a ride: time (live in green), name (opens the stop), platform, delay. */
@Composable
private fun Call(vm: MainViewModel, feed: String, c: RideCall, extra: String?) {
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text(
            TransitText.clock(c.expected ?: c.planned), modifier = Modifier.width(48.dp),
            color = if (c.expected != null) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface,
            fontWeight = FontWeight.SemiBold,
        )
        Column(Modifier.weight(1f)) {
            Text(c.stop.name, style = MaterialTheme.typography.bodyMedium, color = MaterialTheme.colorScheme.primary,
                textDecoration = TextDecoration.None, modifier = Modifier.clickable { vm.transitOverlay.openStop(feed, c.stop.id) })
            val sub = listOfNotNull(c.platform?.let { "platform $it" }, extra, c.delay?.takeIf { kotlin.math.abs(it) >= 45 }?.let { TransitText.late(it) }).joinToString(" · ")
            if (sub.isNotEmpty()) Text(sub, style = MaterialTheme.typography.labelSmall)
        }
    }
}

@Composable
private fun WalkBlock(vm: MainViewModel, l: Leg, last: Boolean, far: (Double) -> String) {
    var open by remember { mutableStateOf(false) }
    val text = "${if (l.mode == "bike") "Bike" else "Walk"} ${far(l.distance)}, ${DirectionsText.duration(l.duration)}" +
        when { l.mode == "bike" -> ", and leave it at the stop"; last -> " to the destination"; else -> "" }
    Column(Modifier.padding(start = 15.dp)) {
        Row(
            (if (l.steps.size > 1) Modifier.clickable { open = !open } else Modifier).fillMaxWidth().heightIn(min = 40.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Icon(modeIcon(l.mode), contentDescription = null, tint = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.size(20.dp))
            Spacer(Modifier.width(8.dp))
            Text(text, style = MaterialTheme.typography.bodyMedium, modifier = Modifier.weight(1f))
            if (l.steps.size > 1) Icon(if (open) Icons.Rounded.ExpandLess else Icons.Rounded.ExpandMore, contentDescription = if (open) "Hide the way" else "Show the way")
        }
        if (open) l.steps.forEach { s ->
            Row(Modifier.padding(start = 8.dp, top = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                Icon(turnIcon(s.kind), contentDescription = null, tint = MaterialTheme.colorScheme.onSurfaceVariant, modifier = Modifier.padding(end = 8.dp).size(20.dp))
                Text(s.text, style = MaterialTheme.typography.bodySmall, modifier = Modifier.weight(1f))
                if (s.distance > 0) Text(far(s.distance), style = MaterialTheme.typography.labelSmall)
            }
        }
    }
}


private fun dayLabel(isoDate: String): String = runCatching {
    LocalDate.parse(isoDate).format(DateTimeFormatter.ofPattern("EEE d MMM", Locale.getDefault()))
}.getOrDefault(isoDate)

private fun localTime(iso: String): String = runCatching {
    val t = OffsetDateTime.parse(iso).atZoneSameInstant(ZoneId.systemDefault())
    "%02d:%02d".format(t.hour, t.minute)
}.getOrDefault(iso)
