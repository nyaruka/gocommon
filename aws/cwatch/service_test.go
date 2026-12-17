package cwatch_test

import (
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/nyaruka/gocommon/aws/cwatch"
	"github.com/stretchr/testify/assert"
)

func TestService(t *testing.T) {
	// create service for dev environment
	svc, err := cwatch.NewService(t.Context(), "Foo", "dev")
	assert.NoError(t, err)

	err = svc.Send(t.Context(), types.MetricDatum{MetricName: aws.String("NumSheep"), Dimensions: []types.Dimension{{Name: aws.String("Host"), Value: aws.String("foo1")}}, Value: aws.Float64(20)})
	assert.NoError(t, err)
	assert.Equal(t, 1, svc.Client.(*cwatch.DevClient).CallCount())

	// caller's data isn't modified so can be resent
	data := []types.MetricDatum{{MetricName: aws.String("NumGoats"), Dimensions: []types.Dimension{{Name: aws.String("Host"), Value: aws.String("foo1")}}, Value: aws.Float64(5)}}
	assert.NoError(t, svc.Send(t.Context(), data...))
	assert.NoError(t, svc.Send(t.Context(), data...))
	assert.Len(t, data[0].Dimensions, 1)

	// create service for prod environment
	svc, err = cwatch.NewService(t.Context(), "Foo", "prod")
	assert.NoError(t, err)
	assert.NotNil(t, svc)
}
