// report.go holds ReadReport, the front-door entry that reads a finished AI
// run's output file and translates it into zk's Report.

package ai

import "github.com/spacelions/zhongkui/internal/ai/internal/agy"

// ReadReport reads fileName inside outputDir for vendor and translates it into
// zk's Report. An unknown vendor fails with ErrVendor before reading any file.
func ReadReport(vendor, outputDir, fileName string) (Report, error) {
	if err := checkVendor(vendor); err != nil {
		return Report{}, err
	}
	rep, err := agy.Report(outputDir, fileName)
	if err != nil {
		return Report{}, err
	}
	return Report{
		Done:    rep.Done,
		Failure: rep.Failure,
		Result:  rep.Result,
		Session: rep.Session,
	}, nil
}
