package garminsync_test

import "fmt"

// Synthetic Garmin records with the real key names and shapes. Values are
// made up.

const (
	gpsLatitude  = "44.43215"
	gpsLongitude = "26.10531"
)

// ownerAndGPS are the person-name, GPS and bookkeeping fields every Garmin
// activity carries.
const ownerAndGPS = `"ownerId": 999,
  "ownerDisplayName": "ana_runner",
  "ownerFullName": "Ana Runner",
  "ownerProfileImageUrlSmall": "https://example.com/s/profile.png",
  "ownerProfileImageUrlMedium": "https://example.com/m/profile.png",
  "ownerProfileImageUrlLarge": "https://example.com/l/profile.png",
  "startLatitude": ` + gpsLatitude + `,
  "startLongitude": ` + gpsLongitude + `,
  "endLatitude": ` + gpsLatitude + `,
  "endLongitude": ` + gpsLongitude + `,
  "eventType": {
    "typeId": 9,
    "typeKey": "uncategorized"
  },
  "privacy": {
    "typeId": 4,
    "typeKey": "groups"
  },
  "activityUUID": "0b7c",
  "beginTimestamp": 1764745200000,
  "startTimeGMT": "2026-12-03 07:00:00",
  "sportTypeId": 1,
  "manufacturer": "GARMIN",
  "isFavorite": false,
  "favorite": false,
  "hasImages": false,
  "hasVideo": false,
  "isParent": false,
  "parent": false,
  "autoCalcCalories": false,
  "isAutoCalcCalories": false,
  "elevationCorrected": false,
  "isElevationCorrected": false,
  "decoDive": false,
  "isDecoDive": false,
  "summarizedDiveInfo": {
    "summarizedDiveGases": []
  },
  "qualifyingDive": false,
  "manualActivity": false,
  "isManualActivity": false,
  "pr": false,
  "isPR": false,
  "waterEstimated": 700.0,
  "packWeightCalories": 0,
  "minActivityLapDuration": 1.5,
  "userProfileId": 999,
  "deviceId": 3001,
  "timeZoneId": 124`

// runJSON is a run started 2026-12-03 09:00 local (07:00 UTC).
func runJSON(id int64, typeKey string) string {
	return fmt.Sprintf(
		`{
  "activityId": %d,
  "activityName": "Morning Run",
  "startTimeLocal": "2026-12-03 09:00:00",
  "activityType": {
    "typeId": 1,
    "typeKey": %q,
    "parentTypeId": 17
  },
  %s,
  "endTimeGMT": "2026-12-03 07:51:40",
  "locationName": "Riverside",
  "distance": 10123.4,
  "duration": 3005.6,
  "elapsedDuration": 3100.2,
  "movingDuration": 2990.1,
  "averageSpeed": 2.9,
  "avgGradeAdjustedSpeed": 3.0,
  "maxSpeed": 4.0,
  "averageHR": 151.6,
  "maxHR": 172.0,
  "hrTimeInZone_1": 60.0,
  "hrTimeInZone_2": 600.0,
  "hrTimeInZone_3": 1500.0,
  "hrTimeInZone_4": 800.0,
  "hrTimeInZone_5": 45.4,
  "aerobicTrainingEffect": 3.299999952316284,
  "anaerobicTrainingEffect": 0.5,
  "trainingEffectLabel": "AEROBIC_BASE",
  "activityTrainingLoad": 87.53,
  "aerobicTrainingEffectMessage": "IMPROVING_AEROBIC_BASE_8",
  "anaerobicTrainingEffectMessage": "NO_ANAEROBIC_BENEFIT_0",
  "averageRunningCadenceInStepsPerMinute": 168.4,
  "maxRunningCadenceInStepsPerMinute": 180.0,
  "avgStrideLength": 90.38,
  "avgGroundContactTime": 251.7,
  "avgVerticalOscillation": 8.01,
  "avgVerticalRatio": 8.87,
  "avgPower": 250.0,
  "maxPower": 400.0,
  "normPower": 260.0,
  "powerTimeInZone_1": 10.0,
  "powerTimeInZone_2": 20.0,
  "powerTimeInZone_3": 30.0,
  "powerTimeInZone_4": 40.0,
  "powerTimeInZone_5": 50.0,
  "fastestSplit_1000": 300.4,
  "fastestSplit_1609": 500.0,
  "fastestSplit_5000": 1600.0,
  "elevationGain": 45.0,
  "elevationLoss": 44.0,
  "minElevation": 80.2,
  "maxElevation": 120.8,
  "calories": 650.0,
  "differenceBodyBattery": -12,
  "avgRespirationRate": 33.2,
  "minRespirationRate": 20.1,
  "maxRespirationRate": 45.3,
  "moderateIntensityMinutes": 10,
  "vigorousIntensityMinutes": 40,
  "minTemperature": 2.0,
  "maxTemperature": 9.0,
  "lapCount": 10,
  "steps": 9000,
  "splitSummaries": [
    {
      "noOfSplits": 3,
      "duration": 2700.0,
      "splitType": "RWD_RUN",
      "distance": 9500.0,
      "averageSpeed": 3.5
    },
    {
      "noOfSplits": 2,
      "duration": 300.0,
      "splitType": "RWD_WALK",
      "distance": 600.0,
      "averageSpeed": 2.0
    },
    {
      "noOfSplits": 1,
      "duration": 3005.6,
      "splitType": "INTERVAL_ACTIVE",
      "distance": 10123.4,
      "averageSpeed": 2.9
    }
  ]
}`,
		id,
		typeKey,
		ownerAndGPS,
	)
}

// strengthJSON is a strength session; weights in grams, set durations in ms.
const strengthJSON = `{
  "activityId": 201,
  "activityName": "Legs",
  "startTimeLocal": "2026-12-04 18:00:00",
  "activityType": {
    "typeId": 13,
    "typeKey": "strength_training",
    "parentTypeId": 29
  },
  ` + ownerAndGPS + `,
  "endTimeGMT": "2026-12-04 16:45:00",
  "duration": 2700.0,
  "averageHR": 110.2,
  "maxHR": 150.0,
  "hrTimeInZone_1": 900.0,
  "hrTimeInZone_2": 900.0,
  "hrTimeInZone_3": 600.0,
  "hrTimeInZone_4": 300.0,
  "hrTimeInZone_5": 0.0,
  "totalSets": 8,
  "activeSets": 8,
  "totalReps": 77,
  "aerobicTrainingEffect": 1.8,
  "anaerobicTrainingEffect": 0.4,
  "trainingEffectLabel": "RECOVERY",
  "activityTrainingLoad": 20.0,
  "aerobicTrainingEffectMessage": "RECOVERY_5",
  "anaerobicTrainingEffectMessage": "NO_ANAEROBIC_BENEFIT_0",
  "calories": 250.0,
  "differenceBodyBattery": -5,
  "avgElevation": -500.0,
  "splitSummaries": [],
  "summarizedExerciseSets": [
    {
      "category": "CALF_RAISE",
      "reps": 58,
      "volume": 520000,
      "duration": 220628.0,
      "sets": 2,
      "maxWeight": 20000
    },
    {
      "category": "CALF_RAISE",
      "subCategory": "SINGLE_LEG_STANDING_DUMBBELL_CALF_RAISE",
      "reps": 19,
      "volume": 0,
      "duration": 61000.0,
      "sets": 6,
      "maxWeight": 0
    }
  ]
}`

// mobilityJSON is a mobility session, which takes the default rule.
const mobilityJSON = `{
  "activityId": 301,
  "activityName": "Stretch",
  "startTimeLocal": "2026-12-05 07:30:00",
  "activityType": {
    "typeId": 266,
    "typeKey": "mobility",
    "parentTypeId": 29
  },
  ` + ownerAndGPS + `,
  "endTimeGMT": "2026-12-05 05:55:00",
  "distance": 1500.0,
  "duration": 1500.4,
  "movingDuration": 1400.0,
  "averageSpeed": 1.0,
  "maxVerticalSpeed": 0.4,
  "averageHR": 90.0,
  "maxHR": 101.0,
  "hrTimeInZone_1": 125.0,
  "fastestSplit_1000": 400.0,
  "calories": 80.0,
  "avgElevation": -500.0,
  "maxElevation": null,
  "locationName": "Home",
  "activeLengths": 0,
  "lapCount": 1,
  "poolLength": 2500.0,
  "splitSummaries": [],
  "summarizedExerciseSets": [
    {
      "category": "UNKNOWN",
      "reps": 7,
      "volume": 0,
      "duration": 1550782.9,
      "sets": 1,
      "maxWeight": 0
    }
  ],
  "nested": {
    "poolLengthInMeters": 25.0,
    "deviceId": 7,
    "endLatitude": 1.5
  }
}`

// bareRunJSON is an old run with almost nothing recorded.
const bareRunJSON = `{
  "activityId": 401,
  "activityName": "Old run",
  "startTimeLocal": "2015-03-01 10:00:00",
  "activityType": {
    "typeId": 1,
    "typeKey": "running"
  },
  "locationName": null,
  "distance": null
}`

// sleepJSON is the night that ends on day, from 23:30 to 07:15 local.
func sleepJSON(day string) string {
	start := at(day, "23:30:00").AddDate(0, 0, -1).UnixMilli()
	end := at(day, "07:15:00").UnixMilli()
	return fmt.Sprintf(
		`{
  "id": 1764711000000,
  "userProfilePK": 999,
  "calendarDate": %q,
  "sleepTimeSeconds": 27029,
  "napTimeSeconds": 1200,
  "sleepWindowConfirmed": true,
  "sleepStartTimestampGMT": %d,
  "sleepEndTimestampGMT": %d,
  "deepSleepSeconds": 5400,
  "sleepQualityTypePK": null,
  "averageSpO2Value": 94.6,
  "lowestSpO2Value": 88,
  "averageRespirationValue": 14.2,
  "lowestRespirationValue": 10.0,
  "highestRespirationValue": 19.0,
  "avgSleepStress": 18.5,
  "avgHeartRate": 52.0,
  "sleepScoreFeedback": "POSITIVE_DEEP",
  "sleepScoreInsight": "NONE",
  "sleepScorePersonalizedInsight": "NOT_AVAILABLE",
  "sleepScores": {
    "overall": {
      "value": 81,
      "qualifierKey": "GOOD"
    },
    "stress": {
      "qualifierKey": "FAIR"
    }
  },
  "sleepNeed": {
    "userProfilePk": 999,
    "deviceId": 3001,
    "baseline": 480,
    "feedback": "NO_CHANGE"
  },
  "sleepLevels": [
    {
      "startGMT": "2026-12-02T21:30:00.0",
      "activityLevel": 1.0
    }
  ],
  "sleepMovement": [
    {
      "startGMT": "2026-12-02T21:31:00.0",
      "activityLevel": 0.0
    }
  ]
}`,
		day,
		start,
		end,
	)
}

// emptySleepJSON is a day Garmin returned without a night.
const emptySleepJSON = `{
  "id": null,
  "userProfilePK": null,
  "calendarDate": null,
  "sleepTimeSeconds": null,
  "sleepScores": null,
  "deviceRemCapable": true
}`

const dailyJSON = `{
  "uuid": "a1",
  "userProfilePk": 999,
  "calendarDate": "2026-12-03",
  "source": "GARMIN",
  "movement": {
    "steps": {
      "goal": 8000,
      "value": 12345,
      "distanceInMeters": 9800.5
    },
    "floorsAscended": {
      "value": 12
    },
    "floorsDescended": {
      "value": 10
    }
  },
  "calories": {
    "burnedResting": 1500,
    "burnedActive": 700,
    "burnedTotal": 2200
  },
  "heartRate": {
    "minValue": 45,
    "maxValue": 175,
    "restingValue": 50
  },
  "intensityMinutes": {
    "goal": 150,
    "moderate": 20,
    "vigorous": 45
  },
  "respiration": {
    "avgValue": 15,
    "minValue": 9,
    "maxValue": 30
  },
  "stress": {
    "avgLevel": 28,
    "maxLevel": 90,
    "qualifier": "calm",
    "restProportion": 0.7,
    "lowStressProportion": 0.084,
    "mediumStressProportion": 0.02,
    "highStressProportion": 0.006,
    "activityProportion": 0.15,
    "uncategorizedProportion": 0.04
  },
  "bodyBattery": {
    "minValue": 20,
    "maxValue": 95,
    "chargedValue": 60,
    "drainedValue": 70,
    "latestValue": 25,
    "endOfDayDynamicFeedbackEvent": {
      "feedbackShortType": "SHORT",
      "feedbackLongType": "SLEEP_TIME_PASSED"
    },
    "activityEvents": [
      {
        "eventType": "SLEEP",
        "bodyBatteryImpact": 46,
        "deviceId": 3001
      }
    ]
  }
}`

const hrvJSON = `{
  "calendarDate": "2026-12-03",
  "weeklyAvg": 48,
  "lastNightAvg": 51,
  "lastNight5MinHigh": 70,
  "baseline": {
    "lowUpper": 40,
    "balancedLow": 44,
    "balancedUpper": 55,
    "markerValue": 0.5
  },
  "status": "BALANCED",
  "feedbackPhrase": "HRV_BALANCED_1",
  "createTimeStamp": "2026-12-03T05:00:00.0"
}`

const vo2maxJSON = `{
  "generic": {
    "calendarDate": "2026-12-03",
    "vo2MaxPreciseValue": 47.4,
    "vo2MaxValue": 47.0,
    "sport": "RUNNING",
    "subSport": "GENERIC"
  },
  "cycling": null
}`

const vo2maxCyclingJSON = `{
  "generic": {
    "calendarDate": "2026-12-04",
    "vo2MaxPreciseValue": 47.6,
    "vo2MaxValue": 48.0,
    "sport": "RUNNING",
    "subSport": "GENERIC"
  },
  "cycling": {
    "vo2MaxPreciseValue": 44.2,
    "vo2MaxValue": 44.0
  }
}`
