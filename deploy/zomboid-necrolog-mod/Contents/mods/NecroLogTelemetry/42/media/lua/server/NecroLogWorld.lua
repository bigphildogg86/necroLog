if not isServer() then return end

local nextReading = 0
local intervalMs = 60000
local firstTick = true

local function recordClock()
    local clock = getGameTime()
    if not clock then return end
    writeLog("necrolog", string.format("v1|world_weather|%02d:%02d|-|-|-|-",
        clock:getHour(), clock:getMinutes()))
end

local function recordWorld()
    local now = getTimestampMs()
    if firstTick then
        firstTick = false
        nextReading = now + 2000
        return
    end
    if now < nextReading then return end
    nextReading = now + intervalMs

    local clock = getGameTime()
    local climate = getClimateManager()
    if not clock or not climate then return end
    writeLog("necrolog", string.format("v1|world_weather|%02d:%02d|%.2f|%.4f|%.4f|%.4f",
        clock:getHour(), clock:getMinutes(), climate:getTemperature(),
        climate:getRainIntensity(), climate:getFogIntensity(), climate:getSnowIntensity()))
end

Events.OnTick.Add(recordWorld)
Events.OnServerStarted.Add(recordClock)
