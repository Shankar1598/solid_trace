package normalise

import (
	"encoding/json"
	"strconv"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/solidtrace/event_store/models"
)

type MetricPoint struct {
	resource pcommon.Resource
	scope    pcommon.InstrumentationScope
	metric   pmetric.Metric
	point    dataPoint
}

func (p MetricPoint) Attributes() pcommon.Map {
	return p.point.Attributes()
}

type dataPoint interface {
	Attributes() pcommon.Map
	StartTimestamp() pcommon.Timestamp
	Timestamp() pcommon.Timestamp
	Flags() pmetric.DataPointFlags
}

type distribution interface {
	Count() uint64
	HasSum() bool
	Sum() float64
	HasMin() bool
	Min() float64
	HasMax() bool
	Max() float64
}

var metricTypes = map[pmetric.MetricType]string{
	pmetric.MetricTypeSum:                  "sum",
	pmetric.MetricTypeGauge:                "gauge",
	pmetric.MetricTypeHistogram:            "histogram",
	pmetric.MetricTypeExponentialHistogram: "exponential_histogram",
	pmetric.MetricTypeSummary:              "summary",
}

var temporalities = map[pmetric.AggregationTemporality]string{
	pmetric.AggregationTemporalityDelta:      "delta",
	pmetric.AggregationTemporalityCumulative: "cumulative",
}

func AppendMetricPoints(points []MetricPoint, resource pcommon.Resource, scope pcommon.InstrumentationScope, metric pmetric.Metric) []MetricPoint {
	add := func(p dataPoint) { points = append(points, MetricPoint{resource, scope, metric, p}) }
	switch metric.Type() {
	case pmetric.MetricTypeSum:
		for _, p := range metric.Sum().DataPoints().All() {
			add(p)
		}
	case pmetric.MetricTypeGauge:
		for _, p := range metric.Gauge().DataPoints().All() {
			add(p)
		}
	case pmetric.MetricTypeHistogram:
		for _, p := range metric.Histogram().DataPoints().All() {
			add(p)
		}
	case pmetric.MetricTypeExponentialHistogram:
		for _, p := range metric.ExponentialHistogram().DataPoints().All() {
			add(p)
		}
	case pmetric.MetricTypeSummary:
		for _, p := range metric.Summary().DataPoints().All() {
			add(p)
		}
	}
	return points
}

var metricNames = []string{
	"metric.value", "metric.count", "metric.sum", "metric.min", "metric.max",
	"metric.type", "metric.unit", "metric.temporality", "metric.start_time",
}

func OTLPMetric(p MetricPoint, r Receipt) (models.Log, Outcome) {
	s := otlpSent(p.resource, p.scope, flatten(members(p.point.Attributes())), metricNames)
	s.attributes["metric.type"] = quote(metricTypes[p.metric.Type()])
	if unit := p.metric.Unit(); unit != "" {
		s.attributes["metric.unit"] = quote(unit)
	}
	if temporality, ok := temporalities[temporalityOf(p.metric)]; ok {
		s.attributes["metric.temporality"] = quote(temporality)
	}
	if start := p.point.StartTimestamp(); start != 0 {
		s.attributes["metric.start_time"] = quote(start.AsTime().UTC().Format(time.RFC3339Nano))
	}
	if !p.point.Flags().NoRecordedValue() {
		setValues(s.attributes, p.point)
	}

	if t := p.point.Timestamp(); t != 0 {
		s.fields[timeField] = strconv.AppendUint(nil, uint64(t), 10)
	}
	s.fields[level] = quote("info")
	if name := p.metric.Name(); name != "" {
		s.fields[message] = quote(name)
	}
	return normaliseSent(s, r)
}

func setValues(attributes map[string]json.RawMessage, point dataPoint) {
	set := func(name string, d float64) { attributes[name] = appendDouble(nil, d) }
	switch p := point.(type) {
	case pmetric.NumberDataPoint:
		switch p.ValueType() {
		case pmetric.NumberDataPointValueTypeDouble:
			set("metric.value", p.DoubleValue())
		case pmetric.NumberDataPointValueTypeInt:
			set("metric.value", float64(p.IntValue()))
		}
	case distribution:
		set("metric.count", float64(p.Count()))
		if p.HasSum() {
			set("metric.sum", p.Sum())
		}
		if p.HasMin() {
			set("metric.min", p.Min())
		}
		if p.HasMax() {
			set("metric.max", p.Max())
		}
	case pmetric.SummaryDataPoint:
		set("metric.count", float64(p.Count()))
		set("metric.sum", p.Sum())
	}
}

func temporalityOf(metric pmetric.Metric) pmetric.AggregationTemporality {
	switch metric.Type() {
	case pmetric.MetricTypeSum:
		return metric.Sum().AggregationTemporality()
	case pmetric.MetricTypeHistogram:
		return metric.Histogram().AggregationTemporality()
	case pmetric.MetricTypeExponentialHistogram:
		return metric.ExponentialHistogram().AggregationTemporality()
	}
	return pmetric.AggregationTemporalityUnspecified
}
