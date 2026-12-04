// Package ml provides small unsupervised-learning helpers used by APT behavior analytics.
package ml

import (
	"math"

	"gonum.org/v1/gonum/mat"
	"gonum.org/v1/gonum/stat"
)

// ZScoreColumns standardizes each feature column to zero mean and unit variance.
// It is suitable as a preprocessing step for distance-based anomaly detection,
// clustering, PCA and other unsupervised APT detection methods.
func ZScoreColumns(rows [][]float64) *mat.Dense {
	if len(rows) == 0 || len(rows[0]) == 0 {
		return mat.NewDense(0, 0, nil)
	}

	cols := len(rows[0])
	out := mat.NewDense(len(rows), cols, nil)
	for c := 0; c < cols; c++ {
		col := make([]float64, len(rows))
		for r := range rows {
			if c < len(rows[r]) {
				col[r] = rows[r][c]
			}
		}

		mean := stat.Mean(col, nil)
		std := stat.StdDev(col, nil)
		for r := range rows {
			value := 0.0
			if c < len(rows[r]) {
				value = rows[r][c]
			}

			z := 0.0
			if std > 0 {
				z = (value - mean) / std
			}
			out.Set(r, c, z)
		}
	}
	return out
}

// L2NormalizeRows normalizes every row vector to unit length.
// This is useful for frequency, entropy and behavior-distribution features.
func L2NormalizeRows(rows [][]float64) *mat.Dense {
	if len(rows) == 0 || len(rows[0]) == 0 {
		return mat.NewDense(0, 0, nil)
	}

	cols := len(rows[0])
	out := mat.NewDense(len(rows), cols, nil)
	for r := range rows {
		norm := 0.0
		for c := 0; c < cols; c++ {
			value := 0.0
			if c < len(rows[r]) {
				value = rows[r][c]
			}
			norm += value * value
		}
		norm = math.Sqrt(norm)

		for c := 0; c < cols; c++ {
			value := 0.0
			if c < len(rows[r]) {
				value = rows[r][c]
			}
			if norm > 0 {
				value /= norm
			}
			out.Set(r, c, value)
		}
	}
	return out
}

// EuclideanDistance returns the Euclidean distance between two equal-length rows.
// It can be used by K-Means, DBSCAN and nearest-neighbor style anomaly scoring.
func EuclideanDistance(a, b []float64) float64 {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}

	sum := 0.0
	for i := 0; i < n; i++ {
		diff := a[i] - b[i]
		sum += diff * diff
	}
	return math.Sqrt(sum)
}
