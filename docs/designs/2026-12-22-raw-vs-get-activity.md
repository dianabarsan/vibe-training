# `raw` (activity list) vs get activity (2026-12-22)

For the 2026-12-16 threshold run (25411936598). `raw` is the item from `/activitylist-service/activities/search/activities`, stored in `activities.raw`. Get activity is `/activity-service/activity/{id}` (`ActivityDetail`), fetched today. Personal fields (owner, location, GPS, device and profile ids) are hidden.

## In short

- Get activity has most of what the tools read, under other paths (`summaryDTO.…`) and sometimes other names (`aerobicTrainingEffect` is `summaryDTO.trainingEffect`, `avgPower` is `summaryDTO.averagePower`).
- It does **not** have: heart-rate time in zones (`hrTimeInZone_1`…`5`), power time in zones, or fastest splits (1 km, 1 mile, 5 km). (`lapCount` is there, under `metadataDTO.lapCount`.) The tools show these from `raw` today.
- Get activity has fields `raw` lacks: in `summaryDTO`, `averageMovingSpeed`, `minHR`, `minPower`, `averageTemperature`, `totalWork`, `impactLoad`, `directWorkoutComplianceScore` and the stamina fields (`beginPotentialStamina`, `endPotentialStamina`, `minAvailableStamina`); `splitSummaries`, one total per split type, not one per split: for example `INTERVAL_ACTIVE` with `noOfSplits` 4 is 6680.1 m and 1920 s for the four intervals together (average HR 183), `INTERVAL_RECOVERY` 3 splits, 829.5 m. So they can't give the per-lap splits; and `metadataDTO` (28 fields: file format, upload and update dates, sensors, manual activity, personal record, …).
- So get activity's JSON can't be stored in `raw` as it is: the tools read `raw` by the list's paths.

## Shape

- `raw`: one flat object, 100 top-level fields.
- Get activity: 13 top-level fields; the numbers sit inside `summaryDTO` (57 fields), the type in `activityTypeDTO`, plus `metadataDTO`, `timeZoneUnitDTO` and `splitSummaries` (7 items). Top level: `activityId`, `activityUUID`, `activityName`, `userProfileId`, `isMultiSportParent`, `activityTypeDTO`, `eventTypeDTO`, `accessControlRuleDTO`, `timeZoneUnitDTO`, `metadataDTO`, `summaryDTO`, `locationName`, `splitSummaries`.

## The fields the model tools read

`internal/activities/activities_tools.go` reads these paths from `raw`.

| Tool path in `raw` | `raw` value | Same data in get activity | Its value |
|---|---|---|---|
| `activityName` | "Timisoara - Threshold" | `activityName` | "Timisoara - Threshold" |
| `activityTrainingLoad` | 556.85 | `summaryDTO.activityTrainingLoad` | 556.85 |
| `aerobicTrainingEffect` | 5.0 | `summaryDTO.trainingEffect` | 5.0 |
| `aerobicTrainingEffectMessage` | "OVERREACHING_17" | `summaryDTO.aerobicTrainingEffectMessage` | "OVERREACHING_17" |
| `anaerobicTrainingEffect` | 4.3 | `summaryDTO.anaerobicTrainingEffect` | 4.3 |
| `anaerobicTrainingEffectMessage` | "HIGHLY_IMPROVING_ANAEROBIC_CAPACITY_…" | `summaryDTO.anaerobicTrainingEffectMessage` | "HIGHLY_IMPROVING_ANAEROBIC_CAPACITY_…" |
| `averageHR` | 172.0 | `summaryDTO.averageHR` | 172.0 |
| `averageRunningCadenceInStepsPerMinute` | 183.55 | `summaryDTO.averageRunCadence` | 183.55 |
| `averageSpeed` | 3.1 | `summaryDTO.averageSpeed` | 3.1 |
| `avgGradeAdjustedSpeed` | 3.08 | `summaryDTO.avgGradeAdjustedSpeed` | 3.08 |
| `avgGroundContactTime` | 234.9 | `summaryDTO.groundContactTime` | 234.9 |
| `avgPower` | 233.0 | `summaryDTO.averagePower` | 233.0 |
| `avgStrideLength` | 100.12 | `summaryDTO.strideLength` | 100.12 |
| `avgVerticalOscillation` | 7.97 | `summaryDTO.verticalOscillation` | 7.97 |
| `avgVerticalRatio` | 8.04 | `summaryDTO.verticalRatio` | 8.04 |
| `calories` | 607.0 | `summaryDTO.calories` | 607.0 |
| `differenceBodyBattery` | -24 | `summaryDTO.differenceBodyBattery` | -24 |
| `distance` | 11256.27 | `summaryDTO.distance` | 11256.27 |
| `duration` | 3631.88 | `summaryDTO.duration` | 3631.88 |
| `elapsedDuration` | 4144.99 | `summaryDTO.elapsedDuration` | 4144.99 |
| `elevationGain` | 43.0 | `summaryDTO.elevationGain` | 43.0 |
| `elevationLoss` | 31.0 | `summaryDTO.elevationLoss` | 31.0 |
| `fastestSplit_1000` | 283.51 | not there |  |
| `fastestSplit_1609` | 458.8 | not there |  |
| `fastestSplit_5000` | 1712.87 | not there |  |
| `hrTimeInZone_1` | 109.33 | not there |  |
| `hrTimeInZone_2` | 543.14 | not there |  |
| `hrTimeInZone_3` | 545.72 | not there |  |
| `hrTimeInZone_4` | 566.6 | not there |  |
| `hrTimeInZone_5` | 1834.96 | not there |  |
| `lapCount` | 16 | not there |  |
| `locationName` | (hidden) | `locationName` | (hidden) |
| `maxElevation` | 96.2 | `summaryDTO.maxElevation` | 96.2 |
| `maxHR` | 202.0 | `summaryDTO.maxHR` | 202.0 |
| `maxPower` | 327.0 | `summaryDTO.maxPower` | 327.0 |
| `maxRunningCadenceInStepsPerMinute` | 201.0 | `summaryDTO.maxRunCadence` | 201.0 |
| `maxSpeed` | 4.1 | `summaryDTO.maxSpeed` | 4.1 |
| `maxTemperature` | 28.0 | `summaryDTO.maxTemperature` | 28.0 |
| `minElevation` | 85.2 | `summaryDTO.minElevation` | 85.2 |
| `minTemperature` | 7.0 | `summaryDTO.minTemperature` | 7.0 |
| `moderateIntensityMinutes` | 12 | `summaryDTO.moderateIntensityMinutes` | 12 |
| `movingDuration` | 3601.6 | `summaryDTO.movingDuration` | 3601.59 |
| `normPower` | 239.0 | `summaryDTO.normalizedPower` | 239.0 |
| `powerTimeInZone_1` | 689.19 | not there |  |
| `powerTimeInZone_2` | 795.45 | not there |  |
| `powerTimeInZone_3` | 1333.8 | not there |  |
| `powerTimeInZone_4` | 613.95 | not there |  |
| `powerTimeInZone_5` | 26.98 | not there |  |
| `trainingEffectLabel` | "VO2MAX" | `summaryDTO.trainingEffectLabel` | "VO2MAX" |
| `vigorousIntensityMinutes` | 41 | `summaryDTO.vigorousIntensityMinutes` | 41 |

Tool paths with no value in either (fields for other activity types: strength sets, swim, weight): `avgRespirationRate`, `category`, `maxRespirationRate`, `maxWeight`, `minRespirationRate`, `noOfSplits`, `reps`, `sets`, `subCategory`, `totalReps`, `totalSets`, `volume`.

## Every field in `raw`

`activityId`, `activityName`, `startTimeLocal`, `startTimeGMT`, `activityType`, `eventType`, `isFavorite`, `isPR`, `isAutoCalcCalories`, `isParent`, `distance`, `duration`, `elapsedDuration`, `movingDuration`, `elevationGain`, `elevationLoss`, `averageSpeed`, `maxSpeed`, `startLatitude`, `startLongitude`, `hasImages`, `ownerId`, `ownerDisplayName`, `ownerFullName`, `ownerProfileImageUrlSmall`, `ownerProfileImageUrlMedium`, `ownerProfileImageUrlLarge`, `calories`, `bmrCalories`, `averageHR`, `maxHR`, `averageRunningCadenceInStepsPerMinute`, `maxRunningCadenceInStepsPerMinute`, `steps`, `privacy`, `hasVideo`, `beginTimestamp`, `sportTypeId`, `avgPower`, `maxPower`, `aerobicTrainingEffect`, `anaerobicTrainingEffect`, `normPower`, `avgVerticalOscillation`, `avgGroundContactTime`, `avgStrideLength`, `vO2MaxValue`, `avgVerticalRatio`, `minTemperature`, `maxTemperature`, `minElevation`, `maxElevation`, `avgElevation`, `maxDoubleCadence`, `isElevationCorrected`, `isDecoDive`, `summarizedDiveInfo`, `maxVerticalSpeed`, `manufacturer`, `locationName`, `lapCount`, `endLatitude`, `endLongitude`, `waterEstimated`, `trainingEffectLabel`, `activityTrainingLoad`, `minActivityLapDuration`, `aerobicTrainingEffectMessage`, `anaerobicTrainingEffectMessage`, `splitSummaries`, `isManualActivity`, `moderateIntensityMinutes`, `vigorousIntensityMinutes`, `avgGradeAdjustedSpeed`, `differenceBodyBattery`, `fastestSplit_1000`, `fastestSplit_1609`, `fastestSplit_5000`, `fastestSplit_10000`, `hrTimeInZone_1`, `hrTimeInZone_2`, `hrTimeInZone_3`, `hrTimeInZone_4`, `hrTimeInZone_5`, `powerTimeInZone_1`, `powerTimeInZone_2`, `powerTimeInZone_3`, `powerTimeInZone_4`, `powerTimeInZone_5`, `endTimeGMT`, `qualifyingDive`, `activityUUID`, `packWeightCalories`, `pr`, `decoDive`, `manualActivity`, `parent`, `autoCalcCalories`, `elevationCorrected`, `favorite`

## Every field in get activity's `summaryDTO`

`startTimeLocal`, `startTimeGMT`, `startLatitude`, `startLongitude`, `distance`, `duration`, `movingDuration`, `elapsedDuration`, `elevationGain`, `elevationLoss`, `maxElevation`, `minElevation`, `avgElevation`, `averageSpeed`, `averageMovingSpeed`, `maxSpeed`, `calories`, `bmrCalories`, `averageHR`, `maxHR`, `minHR`, `averageRunCadence`, `maxRunCadence`, `averageTemperature`, `maxTemperature`, `minTemperature`, `averagePower`, `maxPower`, `minPower`, `normalizedPower`, `totalWork`, `groundContactTime`, `strideLength`, `verticalOscillation`, `trainingEffect`, `anaerobicTrainingEffect`, `aerobicTrainingEffectMessage`, `anaerobicTrainingEffectMessage`, `verticalRatio`, `endLatitude`, `endLongitude`, `maxVerticalSpeed`, `waterEstimated`, `trainingEffectLabel`, `activityTrainingLoad`, `minActivityLapDuration`, `directWorkoutComplianceScore`, `moderateIntensityMinutes`, `vigorousIntensityMinutes`, `steps`, `beginPotentialStamina`, `endPotentialStamina`, `minAvailableStamina`, `avgGradeAdjustedSpeed`, `differenceBodyBattery`, `impactLoad`, `packWeightCalories`

