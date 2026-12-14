# EventBridge for S3 event notifications

The Datadog Forwarder supports S3 `Object Created` event notifications delivered through Amazon EventBridge, in addition to direct S3 event notifications. EventBridge provides advanced filtering and supports more complex integration patterns.

## Configuration

1. Enable EventBridge notifications on your S3 bucket:

   Using AWS CLI:
   ```bash
   aws s3api put-bucket-notification-configuration \
       --bucket my-bucket \
       --notification-configuration '{
           "EventBridgeConfiguration": {}
       }'
   ```

   Using the AWS Console:
   - Navigate to your S3 bucket.
   - Go to **Properties** > **Event notifications**.
   - Enable **Amazon EventBridge**.

2. Create an EventBridge rule to trigger the Forwarder:

   Using AWS CLI:
   ```bash
   aws events put-rule \
       --name s3-logs-to-datadog \
       --event-pattern '{
           "source": ["aws.s3"],
           "detail-type": ["Object Created"]
       }'

   aws events put-targets \
       --rule s3-logs-to-datadog \
       --targets "Id"="1","Arn"="arn:aws:lambda:REGION:ACCOUNT:function:datadog-forwarder"
   ```

   Using the AWS Console:
   - Navigate to Amazon EventBridge.
   - Create a new rule.
   - Set **Event source** to `aws.s3`.
   - Set **Detail type** to `Object Created`.
   - Add your Datadog Forwarder Lambda as a target.

3. You can filter events by bucket name or object key patterns:
   ```json
   {
     "source": ["aws.s3"],
     "detail-type": ["Object Created"],
     "detail": {
       "bucket": {
         "name": ["my-logs-bucket"]
       },
       "object": {
         "key": [{
           "prefix": "logs/"
         }]
       }
     }
   }
   ```
