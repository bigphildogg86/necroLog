if not isServer() then return end

local nextReading = 0
local intervalMs = 60000
local firstTick = true

local function calendar(clock)
    local date = string.format("%04d-%02d-%02d", clock:getYear(), clock:getMonth() + 1, clock:getDay() + 1)
    local options = getSandboxOptions()
    if not options then return date, "-" end
    -- Match the elapsed-days calculation used by Build 42's utility timers.
    local elapsed = clock:getWorldAgeHours() / 24 + (options:getTimeSinceApo() - 1) * 30
    if elapsed ~= elapsed or elapsed < 0 or elapsed > 1000000 then return date, "-" end
    return date, tostring(math.floor(elapsed))
end

local function recordClock()
    local clock = getGameTime()
    if not clock then return end
    local date, days = calendar(clock)
    writeLog("necrolog", string.format("v2|world_weather|%02d:%02d|-|-|-|-|%s|%s",
        clock:getHour(), clock:getMinutes(), date, days))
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
    local date, days = calendar(clock)
    writeLog("necrolog", string.format("v2|world_weather|%02d:%02d|%.2f|%.4f|%.4f|%.4f|%s|%s",
        clock:getHour(), clock:getMinutes(), climate:getTemperature(),
        climate:getRainIntensity(), climate:getFogIntensity(), climate:getSnowIntensity(), date, days))
end

Events.OnTick.Add(recordWorld)
Events.OnServerStarted.Add(recordClock)
