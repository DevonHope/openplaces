package app.openplaces.ui

import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.rounded.DirectionsBike
import androidx.compose.material.icons.automirrored.rounded.DirectionsWalk
import androidx.compose.material.icons.rounded.DirectionsBus
import androidx.compose.material.icons.rounded.DirectionsBoat
import androidx.compose.material.icons.rounded.DirectionsCar
import androidx.compose.material.icons.rounded.Elevator
import androidx.compose.material.icons.rounded.Flag
import androidx.compose.material.icons.rounded.RoundaboutRight
import androidx.compose.material.icons.rounded.Stairs
import androidx.compose.material.icons.rounded.Straight
import androidx.compose.material.icons.rounded.TripOrigin
import androidx.compose.material.icons.rounded.TurnLeft
import androidx.compose.material.icons.rounded.TurnRight
import androidx.compose.material.icons.rounded.TurnSharpLeft
import androidx.compose.material.icons.rounded.TurnSharpRight
import androidx.compose.material.icons.rounded.TurnSlightLeft
import androidx.compose.material.icons.rounded.TurnSlightRight
import androidx.compose.material.icons.rounded.UTurnLeft
import androidx.compose.material.icons.rounded.UTurnRight

/** How one goes: car, bike, walk or transit. */
fun modeIcon(mode: String) = when (mode) {
    "bike" -> Icons.AutoMirrored.Rounded.DirectionsBike
    "walk" -> Icons.AutoMirrored.Rounded.DirectionsWalk
    "transit" -> Icons.Rounded.DirectionsBus
    else -> Icons.Rounded.DirectionsCar
}

/** What to do at a step (docs/API.md, directions); kinds not known yet go straight on. */
fun turnIcon(kind: String) = when (kind) {
    "start" -> Icons.Rounded.TripOrigin
    "arrive", "arrive-right", "arrive-left" -> Icons.Rounded.Flag
    "slight-right", "ramp-right", "exit-right", "keep-right", "merge-right", "roundabout-exit" -> Icons.Rounded.TurnSlightRight
    "slight-left", "ramp-left", "exit-left", "keep-left", "merge-left" -> Icons.Rounded.TurnSlightLeft
    "right" -> Icons.Rounded.TurnRight
    "left" -> Icons.Rounded.TurnLeft
    "sharp-right" -> Icons.Rounded.TurnSharpRight
    "sharp-left" -> Icons.Rounded.TurnSharpLeft
    "u-turn-right" -> Icons.Rounded.UTurnRight
    "u-turn-left" -> Icons.Rounded.UTurnLeft
    "roundabout" -> Icons.Rounded.RoundaboutRight
    "ferry" -> Icons.Rounded.DirectionsBoat
    "steps" -> Icons.Rounded.Stairs
    "elevator" -> Icons.Rounded.Elevator
    else -> Icons.Rounded.Straight
}
