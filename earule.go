package main

import (
	"flag"
	"fmt"
	"math"
	"mylib2"
	"strconv"
	"time"

	"gonum.org/v1/gonum/stat"

	"go.mongodb.org/mongo-driver/bson"
)

// MFIResult holds the MFI value for a specific date
type MFIResult struct {
	Date         time.Time
	MFI          float64
	TypicalPrice float64
	MoneyFlow    float64
}

func main() {
	var lookback, pro int
	var tup, tlow float64

	fmt.Printf("Welcome to EA Rule %v\n", time.Now())
	envFlag := flag.String("env", "PROD", "Environment: dev or prod")
	lookBackFlag := flag.String("lookback", "272", "number of trading day. Default is 272 which is roughly 13 months")
	periodSizeFlag := flag.String("periodsize", "", "the size of the mad period")
	proFlag := flag.String("pro", "20", "number of look forward days to determine prospective return. Default is 20")
	slopeFlag := flag.String("slope", "N", "Value for Slope is N for negative, P for positive, B for both. Default is N")
	trailingUpperFlag := flag.String("tupper", "", "max value of trailing return")
	trailingLowerFlag := flag.String("tlower", "", "min value of trailing return")
	flag.Parse()

	fmt.Printf("Running with: %v %v %v %v %v %v %v\n", *envFlag, *lookBackFlag, *proFlag, *slopeFlag, *trailingUpperFlag, *trailingLowerFlag, *periodSizeFlag)
	// Initialize the database connection
	mylib2.InitDB(*envFlag)

	lookback, err := strconv.Atoi(*lookBackFlag)
	if err != nil {
		fmt.Printf("invalid lookback value")
		return
	}

	periodSize, err := strconv.Atoi(*periodSizeFlag)
	if err != nil {
		fmt.Printf("invalid lookback value")
		return
	}
	pro, err = strconv.Atoi(*proFlag)
	if err != nil {
		fmt.Printf("invalid prospective value")
		return
	}

	tup, err = strconv.ParseFloat(*trailingUpperFlag, 64)
	if err != nil {
		fmt.Printf("invalid trailing value")
		return
	}
	tlow, err = strconv.ParseFloat(*trailingLowerFlag, 64)
	if err != nil {
		fmt.Printf("invalid trailing value")
		return
	}

	mylib2.DeleteAllGeneric("madperiods")
	mylib2.DeleteAllGeneric("maddetail")
	maxDate, _ := mylib2.FindMaxDateStocksFmp()
	filter := bson.D{{Key: "datadate", Value: maxDate}}
	ok, symbols := mylib2.GetDistinctStrings2(filter, "underlying", "stocksfmp")
	if !ok {
		fmt.Printf("Unable to find any symbols for %v date\n", maxDate)
		return
	}
	for _, symbol := range symbols {
		fmt.Printf("Processing %v, %v\n", symbol, time.Now())
		filter := bson.D{{Key: "underlying", Value: symbol}}
		hist, _ := mylib2.GetStockPrices(filter)
		buildPeriods(hist, lookback, pro, *slopeFlag, tup, tlow, periodSize)
	}
}

func buildPeriods(hist []mylib2.StockEodDataHistoricalRecFmp, lookback int, pro int, slopeFlag string, tup float64, tlow float64, periodSize int) {
	var startPos, endPos, trailingReturnPos int
	var insertArray []interface{}
	var haveMFI bool = true
	var pList []mylib2.MadPeriodRec

	mfiMap := make(map[int]MFIResult)
	histMap := make(map[int]mylib2.StockEodDataHistoricalRecFmp)

	for i, rec := range hist {
		histMap[i] = rec
	}

	if len(hist) > lookback {
		// the first starting point will be 20 days back from the latest date (curent date) therefore from the end of the hist array
		startPos = len(hist) - pro
	}
	MFIData, err := CalculateMFI(hist[0].Underlying, hist)
	if err != nil {
		haveMFI = false
	} else {
		for i, mfirec := range MFIData {
			mfiMap[i] = mfirec
		}
	}
	for i := startPos; i > 5000; i-- {
		var madPeriod mylib2.MadPeriodRec

		trailingReturnPos = i - lookback

		if trailingReturnPos < 0 {
			break
		}

		endPos = i - periodSize
		madPeriod.PeriodNum = i
		eRec := histMap[i]
		sRec := histMap[endPos]
		trailRec := histMap[trailingReturnPos]
		madPeriod.TrailingReturnPrice = trailRec.AdjClose
		madPeriod.TrailingDate = trailRec.Datadate
		madPeriod.PeriodStart = sRec.Datadate
		madPeriod.PeriodEnd = eRec.Datadate
		madPeriod.Symbol = sRec.Underlying
		madPeriod.StartPrice = sRec.AdjClose
		madPeriod.EndPrice = eRec.AdjClose
		filter := bson.D{{Key: "underlying", Value: madPeriod.Symbol}, {Key: "datadate", Value: madPeriod.PeriodStart}}
		shist, ok := mylib2.GetStockHistoryData(filter)
		if ok {
			madPeriod.IV365RankStart = shist[0].IVPercentile365
			if madPeriod.IV365RankStart < 0.25 {
				madPeriod.IVQuartileStart = 1
			} else if madPeriod.IV365RankStart < 0.5 {
				madPeriod.IVQuartileStart = 2
			} else if madPeriod.IV365RankStart < 0.75 {
				madPeriod.IVQuartileStart = 3
			} else {
				madPeriod.IVQuartileStart = 4
			}
		}
		filter = bson.D{{Key: "underlying", Value: madPeriod.Symbol}, {Key: "datadate", Value: madPeriod.PeriodEnd}}
		shist, ok = mylib2.GetStockHistoryData(filter)
		if ok {
			madPeriod.IV365RankEnd = shist[0].IVPercentile365
		}
		if madPeriod.IV365RankStart > 0 {
			madPeriod.IV365RankChangePct = (madPeriod.IV365RankEnd - madPeriod.IV365RankStart) / madPeriod.IV365RankStart
		}
		if eRec.AdjClose > 0 {
			madPeriod.TrailingReturn = (madPeriod.EndPrice - madPeriod.TrailingReturnPrice) / madPeriod.TrailingReturnPrice
		}
		proRec := histMap[i+pro-1]
		madPeriod.ProspectivePrice = proRec.AdjClose
		madPeriod.ProspectiveDate = proRec.Datadate
		madPeriod.ProspectiveReturn = (madPeriod.ProspectivePrice - madPeriod.EndPrice) / madPeriod.EndPrice
		if madPeriod.TrailingReturn >= tlow && madPeriod.TrailingReturn <= tup {
			madPeriod.MadSum, madPeriod.Slope, madPeriod.RetStd = calcMadSum(hist[endPos : i+1])
			if haveMFI {
				madPeriod.MFI = mfiMap[i].MFI
				madPeriod.MoneyFlow = mfiMap[i].MoneyFlow
			}
			if madPeriod.MadSum < 10000 { // exclude large outliers
				pList = append(pList, madPeriod)
			}

		}
	}
	for _, pRec := range pList {
		if (pRec.Slope < 0 && slopeFlag == "N") || (pRec.Slope > 0 && slopeFlag == "P") || (slopeFlag == "B") {
			insertArray = append(insertArray, pRec)
		}
	}
	mylib2.InsertManyGeneric(insertArray, "madperiods")
}

func calcMadSum(thisSlice []mylib2.StockEodDataHistoricalRecFmp) (float64, float64, float64) {
	var madSum float64
	var rise, run, slope float64
	var dayZeroPrice float64
	var returns []float64
	var lastPrice float64

	/*
		type MadRec struct {
			Symbol    string
			Datadate  time.Time
			PeriodNum int
			DayNum    int
			LineValue float64
			UPrice    float64
			Diff      float64
		}
	*/
	// var insertArray []interface{}

	rise = thisSlice[len(thisSlice)-1].AdjClose - thisSlice[0].AdjClose
	run = float64(len(thisSlice))
	slope = rise / run
	dayZeroPrice = thisSlice[0].AdjClose
	for i, rec := range thisSlice {
		var mad float64
		//var madrec MadRec
		if i == 0 {
			mad = 0
			returns = append(returns, 0)
			lastPrice = rec.AdjClose
		} else {
			lastRet := (rec.AdjClose - lastPrice) / lastPrice
			returns = append(returns, lastRet)
			lastPrice = rec.AdjClose

			lineVal := dayZeroPrice*slope*float64(i) + dayZeroPrice
			mad = math.Abs(lineVal-rec.AdjClose) / math.Abs(lineVal)
			madSum = madSum + mad
		}
		//madrec.Symbol = thisSlice[0].Underlying
		//madrec.Datadate = rec.Datadate
		//madrec.UPrice = rec.AdjClose
		//madrec.DayNum = i
		//madrec.PeriodNum = period

		//insertArray = append(insertArray, madrec)
	}
	//mylib2.InsertManyGeneric(insertArray, "maddetail")
	stdDev := stat.StdDev(returns, nil)
	return madSum / float64(len(thisSlice)), slope, stdDev
}

// CalculateMFI calculates the Money Flow Index for a stock symbol
// symbol: stock ticker (e.g., "AAPL")
// startDate: beginning of date range
// endDate: end of date range
// period: lookback period for MFI calculation (typically 14)
func CalculateMFI(symbol string, stockData []mylib2.StockEodDataHistoricalRecFmp) ([]MFIResult, error) {

	// Calculate MFI for each day
	var results []MFIResult

	for i := 1; i < len(stockData); i++ {

		mfi, typicalPrice, moneyFlow := calculateMFIForDay(stockData, i, 14)

		results = append(results, MFIResult{
			Date:         stockData[i].Datadate,
			MFI:          mfi,
			TypicalPrice: typicalPrice,
			MoneyFlow:    moneyFlow,
		})
	}

	return results, nil
}

// calculateMFIForDay calculates MFI for a specific day using prior period data
func calculateMFIForDay(data []mylib2.StockEodDataHistoricalRecFmp, currentIndex, period int) (float64, float64, float64) {
	var positiveMoneyFlow float64
	var negativeMoneyFlow float64

	// Calculate typical price and money flow for the current day
	currentTypicalPrice := (data[currentIndex].High + data[currentIndex].Low + data[currentIndex].Close) / 3.0
	currentMoneyFlow := currentTypicalPrice * float64(data[currentIndex].Volum)

	// Look back 'period' days
	for j := currentIndex - period + 1; j <= currentIndex; j++ {
		if j < 0 {
			continue
		}

		// Calculate typical price
		typicalPrice := (data[j].High + data[j].Low + data[j].Close) / 3.0
		rawMoneyFlow := typicalPrice * float64(data[j].Volum)

		// Compare with previous day's typical price
		if j > 0 {
			prevTypicalPrice := (data[j-1].High + data[j-1].Low + data[j-1].Close) / 3.0

			if typicalPrice > prevTypicalPrice {
				positiveMoneyFlow += rawMoneyFlow
			} else if typicalPrice < prevTypicalPrice {
				negativeMoneyFlow += rawMoneyFlow
			}
			// If equal, money flow is neither positive nor negative (ignored)
		}
	}

	// Calculate Money Flow Ratio and MFI
	var mfi float64
	if negativeMoneyFlow == 0 {
		// Avoid division by zero - if no negative flow, MFI is 100
		mfi = 100.0
	} else {
		moneyRatio := positiveMoneyFlow / negativeMoneyFlow
		mfi = 100.0 - (100.0 / (1.0 + moneyRatio))
	}

	return mfi, currentTypicalPrice, currentMoneyFlow
}

/*
// GetLatestMFI returns the most recent MFI value for a symbol
func GetLatestMFI(symbol string, period int) (float64, error) {
	endDate := time.Now()
	startDate := endDate.AddDate(0, 0, -1) // Just need the latest

	results, err := CalculateMFI(symbol, startDate, endDate, period)
	if err != nil {
		return 0, err
	}

	if len(results) == 0 {
		return 0, errors.New("no MFI data available")
	}

	return results[len(results)-1].MFI, nil
}
*/
// CalculateMFISimple is a simplified version that returns just MFI values without dates
/*
func CalculateMFISimple(symbol string, startDate, endDate time.Time, period int) ([]float64, error) {
	results, err := CalculateMFI(symbol, startDate, endDate, period)
	if err != nil {
		return nil, err
	}

	mfiValues := make([]float64, len(results))
	for i, result := range results {
		mfiValues[i] = result.MFI
	}

	return mfiValues, nil
}
*/
