package utils

import "math"

// GeoDistanceMeters returns the great-circle distance between two coordinates in meters.
func GeoDistanceMeters(lon1, lat1, lon2, lat2 float64) float64 {
	const radians = math.Pi / 180
	const earthRadius = 6371000
	latitudeDelta := (lat2 - lat1) * radians
	longitudeDelta := (lon2 - lon1) * radians
	a := math.Pow(math.Sin(latitudeDelta/2), 2) + math.Cos(lat1*radians)*math.Cos(lat2*radians)*math.Pow(math.Sin(longitudeDelta/2), 2)
	// Rounding near antipodal points may put a just outside [0, 1].
	a = math.Max(0, math.Min(1, a))
	return 2 * earthRadius * math.Atan2(math.Sqrt(a), math.Sqrt(1-a))
}
