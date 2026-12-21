package parts

import "math"

// gimbal is the cosine of Y below which Blender takes Y as ±90°: its 16
// FLT_EPSILON.
const gimbal = 16 * 0x1p-23

// EulerXYZDeg are Blender's XYZ Euler angles in degrees of a turn qBlender,
// a quaternion [x, y, z, w] in Blender's axes, read from its rotation
// matrix as Blender's to_euler('XYZ') reads them: X turns first, then Y,
// then Z, about the fixed axes (the matrix Rz·Ry·Rx), so typed into an
// object's XYZ Euler rotation they give the turn. With Y at ±90° Blender
// reads X and Z together as X; of a turn's two readings it gives the one
// with the smaller angles. It is the page's eulerXYZDeg
// (page/src/viewer/adjust/math.js) in Go, and both are tested against
// testdata/adjust/euler-blender.json, Blender's own angles.
func EulerXYZDeg(qBlender [4]float64) [3]float64 {
	x, y, z, w := qBlender[0], qBlender[1], qBlender[2], qBlender[3]
	m11, m21, m31 := 1-2*(y*y+z*z), 2*(x*y+w*z), 2*(x*z-w*y)
	m22, m23 := 1-2*(x*x+z*z), 2*(y*z-w*x)
	m32, m33 := 2*(y*z+w*x), 1-2*(x*x+y*y)
	cy := math.Hypot(m11, m21)
	if cy <= gimbal {
		return degrees([3]float64{math.Atan2(-m23, m22), math.Atan2(-m31, cy), 0})
	}
	one := [3]float64{math.Atan2(m32, m33), math.Atan2(-m31, cy), math.Atan2(m21, m11)}
	other := [3]float64{math.Atan2(-m32, -m33), math.Atan2(-m31, -cy), math.Atan2(-m21, -m11)}
	if size(one) > size(other) {
		return degrees(other)
	}
	return degrees(one)
}

// size is the sum of a reading's angles' sizes.
func size(angles [3]float64) float64 {
	return math.Abs(angles[0]) + math.Abs(angles[1]) + math.Abs(angles[2])
}

// degrees are angles in radians in degrees.
func degrees(radians [3]float64) [3]float64 {
	for i := range radians {
		radians[i] = radians[i] * 180 / math.Pi
	}
	return radians
}
