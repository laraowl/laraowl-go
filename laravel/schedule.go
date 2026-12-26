package laravel

import (
	"context"

	"go.laravel.com/schedule"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
)

// Laravel Go starts internal spans without a task attribute for scheduled tasks.
// Register the callbacks with laravel.ListenAtDispatch. Do not send command arguments.
func TaskStarting(ctx context.Context, e schedule.TaskStarting) error {
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("task", e.Task.Name))
	return nil
}

func TaskFailed(ctx context.Context, e schedule.TaskFailed) error {
	// Admission can fail before TaskStarting. Re-tagging does not create another span.
	trace.SpanFromContext(ctx).SetAttributes(attribute.String("task", e.Result.Task.Name))
	return nil
}

// TaskSkipped needs its own span because the framework skips before starting one.
func TaskSkipped(tracer trace.Tracer) func(context.Context, schedule.TaskSkipped) error {
	return func(ctx context.Context, e schedule.TaskSkipped) error {
		_, span := tracer.Start(ctx, "scheduled_task", trace.WithAttributes(
			attribute.String("task", e.Task.Name), attribute.Bool("task.skipped", true)))
		span.End()
		return nil
	}
}
